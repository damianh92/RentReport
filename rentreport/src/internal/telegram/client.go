// Package telegram is a minimal Bot API client covering the handful of methods
// the add-on needs. It has no third party dependencies on purpose: the whole
// add-on ships as one small static binary.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultAPIBase is the public Bot API endpoint.
const DefaultAPIBase = "https://api.telegram.org"

// pollTimeout is the long polling window. The HTTP client must tolerate at
// least this much silence.
const pollTimeout = 30 * time.Second

// maxDownloadSize caps how much of a file the add-on will pull into memory.
// The Bot API refuses to serve downloads above 20 MB anyway.
const maxDownloadSize = 25 << 20

// Client talks to the Telegram Bot API.
type Client struct {
	token   string
	apiBase string
	http    *http.Client
}

// Option customises a Client.
type Option func(*Client)

// WithAPIBase overrides the API endpoint, used by the tests.
func WithAPIBase(base string) Option {
	return func(c *Client) { c.apiBase = strings.TrimSuffix(base, "/") }
}

// WithHTTPClient overrides the HTTP client.
func WithHTTPClient(h *http.Client) Option {
	return func(c *Client) { c.http = h }
}

// New builds a client for the given bot token.
func New(token string, opts ...Option) *Client {
	c := &Client{
		token:   token,
		apiBase: DefaultAPIBase,
		http: &http.Client{
			// Comfortably above the long polling window so a quiet chat is
			// not mistaken for a stalled request.
			Timeout: pollTimeout + 30*time.Second,
		},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// APIError is a non-ok response from the Bot API.
type APIError struct {
	Method      string
	Code        int
	Description string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("telegram %s: %d %s", e.Method, e.Code, e.Description)
}

// IsUnauthorized reports whether the bot token was rejected. Retrying does not
// help, so the caller should stop rather than spin.
func IsUnauthorized(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Code == http.StatusUnauthorized
}

type response struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
}

func (c *Client) call(ctx context.Context, method string, payload, out any) error {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("encoding %s payload: %w", method, err)
		}
		body = bytes.NewReader(encoded)
	}

	endpoint := fmt.Sprintf("%s/bot%s/%s", c.apiBase, c.token, method)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return fmt.Errorf("building %s request: %w", method, c.redact(err))
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("calling %s: %w", method, c.redact(err))
	}
	defer resp.Body.Close()

	var decoded response
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		return fmt.Errorf("decoding %s response: %w", method, err)
	}

	if !decoded.OK {
		code := decoded.ErrorCode
		if code == 0 {
			code = resp.StatusCode
		}
		return &APIError{Method: method, Code: code, Description: decoded.Description}
	}

	if out == nil {
		return nil
	}
	if err := json.Unmarshal(decoded.Result, out); err != nil {
		return fmt.Errorf("decoding %s result: %w", method, err)
	}
	return nil
}

// GetMe returns the bot account, used at startup to validate the token.
func (c *Client) GetMe(ctx context.Context) (*User, error) {
	user := &User{}
	if err := c.call(ctx, "getMe", nil, user); err != nil {
		return nil, err
	}
	return user, nil
}

// GetUpdates long polls for new updates starting at offset.
func (c *Client) GetUpdates(ctx context.Context, offset int64) ([]Update, error) {
	return c.GetUpdatesWithin(ctx, offset, pollTimeout)
}

// GetUpdatesWithin is GetUpdates with a shorter wait, for when the caller has
// something to finish as soon as Telegram goes quiet. The wait is rounded
// down to whole seconds, and anything under a second asks Telegram not to
// wait at all.
func (c *Client) GetUpdatesWithin(ctx context.Context, offset int64, wait time.Duration) ([]Update, error) {
	wait = min(wait, pollTimeout)
	payload := map[string]any{
		"offset":  offset,
		"timeout": int(wait.Seconds()),
		// Everything else (edits, joins, reactions) is noise for this add-on.
		"allowed_updates": []string{"message", "callback_query"},
	}

	var updates []Update
	if err := c.call(ctx, "getUpdates", payload, &updates); err != nil {
		return nil, err
	}
	return updates, nil
}

// SendMessageParams are the options of SendMessage.
type SendMessageParams struct {
	ChatID           int64
	Text             string
	ReplyToMessageID int64
	Keyboard         *InlineKeyboardMarkup
	// ForceReply asks for an answer instead of showing buttons; it is
	// ignored when Keyboard is set.
	ForceReply *ForceReply
}

// SendMessage posts a message and returns it.
func (c *Client) SendMessage(ctx context.Context, params SendMessageParams) (*Message, error) {
	payload := map[string]any{
		"chat_id": params.ChatID,
		"text":    params.Text,
	}
	if params.ReplyToMessageID != 0 {
		payload["reply_to_message_id"] = params.ReplyToMessageID
		// The receipt may have been deleted while we were working.
		payload["allow_sending_without_reply"] = true
	}
	switch {
	case params.Keyboard != nil:
		payload["reply_markup"] = params.Keyboard
	case params.ForceReply != nil:
		payload["reply_markup"] = params.ForceReply
	}

	message := &Message{}
	if err := c.call(ctx, "sendMessage", payload, message); err != nil {
		return nil, err
	}
	return message, nil
}

// EditMessage rewrites a message the bot sent earlier. Passing a nil keyboard
// removes the buttons, which is how a resolved confirmation is closed.
func (c *Client) EditMessage(ctx context.Context, chatID, messageID int64, text string, keyboard *InlineKeyboardMarkup) error {
	payload := map[string]any{
		"chat_id":    chatID,
		"message_id": messageID,
		"text":       text,
	}
	if keyboard != nil {
		payload["reply_markup"] = keyboard
	} else {
		payload["reply_markup"] = InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{}}
	}

	err := c.call(ctx, "editMessageText", payload, nil)
	// Telegram rejects an edit that would not change anything; that is not a
	// failure for our purposes.
	var apiErr *APIError
	if errors.As(err, &apiErr) && strings.Contains(apiErr.Description, "message is not modified") {
		return nil
	}
	return err
}

// AnswerCallback acknowledges a button press. Telegram shows a spinner on the
// button until this is called.
func (c *Client) AnswerCallback(ctx context.Context, callbackID, text string) error {
	payload := map[string]any{"callback_query_id": callbackID}
	if text != "" {
		payload["text"] = text
	}
	return c.call(ctx, "answerCallbackQuery", payload, nil)
}

// SetCommands publishes the command menu shown in Telegram clients.
func (c *Client) SetCommands(ctx context.Context, commands []BotCommand) error {
	return c.call(ctx, "setMyCommands", map[string]any{"commands": commands}, nil)
}

// Download fetches a file by its file ID and returns its bytes.
func (c *Client) Download(ctx context.Context, fileID string) ([]byte, error) {
	file := &File{}
	if err := c.call(ctx, "getFile", map[string]any{"file_id": fileID}, file); err != nil {
		return nil, err
	}
	if file.FilePath == "" {
		return nil, fmt.Errorf("telegram getFile: no path returned for %s", fileID)
	}

	endpoint := fmt.Sprintf("%s/file/bot%s/%s", c.apiBase, c.token, filePathSegments(file.FilePath))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("building download request: %w", c.redact(err))
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("downloading file: %w", c.redact(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("downloading file: unexpected status %s", resp.Status)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDownloadSize+1))
	if err != nil {
		return nil, fmt.Errorf("reading file: %w", err)
	}
	if len(data) > maxDownloadSize {
		return nil, fmt.Errorf("file is larger than the %d MB limit", maxDownloadSize>>20)
	}
	return data, nil
}

// redact strips the bot token out of an error. Transport errors quote the
// request URL, and the Bot API puts the token in the path, so an unredacted
// error would leak the token into the add-on log.
func (c *Client) redact(err error) error {
	if err == nil || c.token == "" {
		return err
	}
	message := strings.ReplaceAll(err.Error(), c.token, "***")
	if message == err.Error() {
		return err
	}
	return errors.New(message)
}

// filePathSegments escapes a Bot API file path while keeping its separators.
func filePathSegments(path string) string {
	parts := strings.Split(path, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}
