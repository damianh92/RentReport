package telegram

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAPIErrorIsReported(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": false, "error_code": 401, "description": "Unauthorized",
		})
	}))
	defer server.Close()

	client := New("bad-token", WithAPIBase(server.URL))
	_, err := client.GetMe(context.Background())
	if err == nil {
		t.Fatal("expected an error")
	}
	if !IsUnauthorized(err) {
		t.Errorf("IsUnauthorized(%v) = false, want true", err)
	}
}

// TestEditMessageIgnoresUnmodified covers Telegram rejecting an edit that
// changes nothing, which happens when a period button is tapped twice.
func TestEditMessageIgnoresUnmodified(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": false, "error_code": 400,
			"description": "Bad Request: message is not modified",
		})
	}))
	defer server.Close()

	client := New("token", WithAPIBase(server.URL))
	if err := client.EditMessage(context.Background(), 1, 2, "same text", nil); err != nil {
		t.Errorf("an unmodified edit should be tolerated, got %v", err)
	}
}

func TestDownloadUsesTheFilePath(t *testing.T) {
	const payload = "receipt bytes"

	var requestedPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/file/") {
			requestedPath = r.URL.Path
			_, _ = w.Write([]byte(payload))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"result": map[string]any{
				"file_id": "abc", "file_path": "documents/file 1.pdf", "file_size": len(payload),
			},
		})
	}))
	defer server.Close()

	client := New("token", WithAPIBase(server.URL))
	data, err := client.Download(context.Background(), "abc")
	if err != nil {
		t.Fatalf("downloading: %v", err)
	}
	if string(data) != payload {
		t.Errorf("downloaded %q, want %q", data, payload)
	}
	// The separators must survive escaping, the spaces must not.
	if !strings.HasSuffix(requestedPath, "/documents/file 1.pdf") {
		t.Errorf("requested path = %q", requestedPath)
	}
}

func TestLargestPhotoPicksTheBiggestRendition(t *testing.T) {
	msg := &Message{Photo: []PhotoSize{
		{FileID: "s", FileSize: 100},
		{FileID: "l", FileSize: 9000},
		{FileID: "m", FileSize: 2000},
	}}

	if got := msg.LargestPhoto(); got == nil || got.FileID != "l" {
		t.Errorf("LargestPhoto() = %+v, want the 9000 byte rendition", got)
	}

	if (&Message{}).LargestPhoto() != nil {
		t.Error("a message without photos should report none")
	}
}

// TestErrorsDoNotLeakTheToken guards the add-on log: the Bot API carries the
// token in the request URL, so an unredacted transport error would publish it.
func TestErrorsDoNotLeakTheToken(t *testing.T) {
	const token = "123456:SECRET-BOT-TOKEN"

	// A closed server guarantees a transport error carrying the request URL.
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	base := server.URL
	server.Close()

	client := New(token, WithAPIBase(base))

	if _, err := client.GetMe(context.Background()); err == nil {
		t.Fatal("expected a transport error")
	} else if strings.Contains(err.Error(), token) {
		t.Errorf("error leaks the bot token: %v", err)
	}

	if _, err := client.Download(context.Background(), "abc"); err == nil {
		t.Fatal("expected a transport error")
	} else if strings.Contains(err.Error(), token) {
		t.Errorf("download error leaks the bot token: %v", err)
	}
}
