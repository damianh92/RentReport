package telegram

// Update is a single entry returned by getUpdates. Only the fields the add-on
// acts on are decoded.
type Update struct {
	UpdateID      int64          `json:"update_id"`
	Message       *Message       `json:"message"`
	ChannelPost   *Message       `json:"channel_post"`
	CallbackQuery *CallbackQuery `json:"callback_query"`
}

// Incoming returns the message carried by the update, whether it arrived in a
// chat or in a channel.
func (u Update) Incoming() *Message {
	if u.Message != nil {
		return u.Message
	}
	return u.ChannelPost
}

// Message is a Telegram message.
type Message struct {
	MessageID int64       `json:"message_id"`
	From      *User       `json:"from"`
	Chat      Chat        `json:"chat"`
	Date      int64       `json:"date"`
	Text      string      `json:"text"`
	Caption   string      `json:"caption"`
	Photo     []PhotoSize `json:"photo"`
	Document  *Document   `json:"document"`
	// MediaGroupID is shared by the messages of an album: several photos or
	// files sent together arrive as one message each, tied by this ID.
	MediaGroupID string `json:"media_group_id"`
	// ReplyToMessage is the message this one answers, when it is a reply.
	ReplyToMessage *Message `json:"reply_to_message"`
}

// LargestPhoto returns the highest resolution rendition of a photo message,
// or nil when the message carries no photo. Telegram sorts the array by size
// but the contract is not documented, so pick the maximum explicitly.
func (m *Message) LargestPhoto() *PhotoSize {
	var largest *PhotoSize
	for i := range m.Photo {
		if largest == nil || m.Photo[i].FileSize > largest.FileSize {
			largest = &m.Photo[i]
		}
	}
	return largest
}

// Chat identifies where a message was posted.
type Chat struct {
	ID    int64  `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title"`
}

// User is a Telegram account, human or bot.
type User struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	Username  string `json:"username"`
}

// Name returns the friendliest available label for a user.
func (u *User) Name() string {
	if u == nil {
		return "unknown"
	}
	if u.FirstName != "" {
		return u.FirstName
	}
	if u.Username != "" {
		return "@" + u.Username
	}
	return "unknown"
}

// PhotoSize is one rendition of a photo message. Photos are recompressed by
// Telegram and carry no file name.
type PhotoSize struct {
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	FileSize     int64  `json:"file_size"`
}

// Document is a file sent without recompression, which is how PDFs and
// original quality images arrive.
type Document struct {
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id"`
	FileName     string `json:"file_name"`
	MimeType     string `json:"mime_type"`
	FileSize     int64  `json:"file_size"`
}

// CallbackQuery is produced when an inline keyboard button is pressed.
type CallbackQuery struct {
	ID      string   `json:"id"`
	From    *User    `json:"from"`
	Message *Message `json:"message"`
	Data    string   `json:"data"`
}

// File is the result of getFile and carries the path used to download it.
type File struct {
	FileID   string `json:"file_id"`
	FilePath string `json:"file_path"`
	FileSize int64  `json:"file_size"`
}

// InlineKeyboardButton is a single button of an inline keyboard. Callback data
// is limited to 64 bytes by the Bot API.
type InlineKeyboardButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data,omitempty"`
}

// InlineKeyboardMarkup is the keyboard attached to a message.
type InlineKeyboardMarkup struct {
	InlineKeyboard [][]InlineKeyboardButton `json:"inline_keyboard"`
}

// ForceReply asks the client to open a reply to the message it is attached
// to, which is how the bot asks for a line of text.
type ForceReply struct {
	ForceReply            bool   `json:"force_reply"`
	InputFieldPlaceholder string `json:"input_field_placeholder,omitempty"`
}

// BotCommand is an entry of the command menu shown in Telegram clients.
type BotCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}
