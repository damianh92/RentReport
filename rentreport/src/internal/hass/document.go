package hass

import (
	"time"

	"rentreport/internal/period"
	"rentreport/internal/store"
	"rentreport/internal/whatsapp"
)

// historyLimit bounds the receipt list carried as an attribute. Attributes are
// republished whole on every change, so the list stays short even though the
// history file keeps years of them.
const historyLimit = 24

// report is the single retained document every entity reads. One publication
// updates the whole device, which keeps the broker traffic to a minimum.
type report struct {
	Status           string           `json:"status"`
	StatusAttributes statusAttributes `json:"status_attributes"`

	Period           string           `json:"period"`
	PeriodAttributes periodAttributes `json:"period_attributes"`

	// LastDelivery is null until a receipt has been forwarded, which Home
	// Assistant renders as unknown rather than as a bogus timestamp.
	LastDelivery           *string            `json:"last_delivery"`
	LastDeliveryAttributes deliveryAttributes `json:"last_delivery_attributes"`

	Receipts           int                `json:"receipts"`
	ReceiptsAttributes receiptsAttributes `json:"receipts_attributes"`

	WhatsApp           string             `json:"whatsapp"`
	WhatsAppAttributes whatsappAttributes `json:"whatsapp_attributes"`

	Drive           string          `json:"drive"`
	DriveAttributes driveAttributes `json:"drive_attributes"`
}

type statusAttributes struct {
	Ready    bool     `json:"ready"`
	Pending  int      `json:"pending"`
	Receipts int      `json:"receipts"`
	Missing  []string `json:"missing"`
	Timezone string   `json:"timezone"`
	Version  string   `json:"version"`
}

type periodAttributes struct {
	Label       string `json:"label"`
	Year        int    `json:"year"`
	Month       int    `json:"month"`
	RolloverDay int    `json:"rollover_day"`
	// Archived reports whether this period already has a receipt, which is
	// what an automation reminding you to pay the rent keys off.
	Archived  bool   `json:"archived"`
	Delivered bool   `json:"delivered"`
	File      string `json:"file,omitempty"`
}

type deliveryAttributes struct {
	Period    string `json:"period,omitempty"`
	Label     string `json:"label,omitempty"`
	File      string `json:"file,omitempty"`
	Status    string `json:"status,omitempty"`
	Archived  string `json:"archived,omitempty"`
	Recipient string `json:"recipient,omitempty"`
	URL       string `json:"url,omitempty"`
	Error     string `json:"error,omitempty"`
}

type receiptsAttributes struct {
	Receipts []receiptEntry `json:"receipts"`
}

type receiptEntry struct {
	Period    string `json:"period"`
	Label     string `json:"label"`
	File      string `json:"file"`
	Status    string `json:"status"`
	Archived  string `json:"archived"`
	Delivered string `json:"delivered,omitempty"`
	URL       string `json:"url,omitempty"`
	Error     string `json:"error,omitempty"`
}

type whatsappAttributes struct {
	State     string `json:"state"`
	Detail    string `json:"detail,omitempty"`
	Phone     string `json:"phone,omitempty"`
	Recipient string `json:"recipient,omitempty"`
	Error     string `json:"error,omitempty"`
	// OfflineSince lets an automation act on the length of an outage without
	// having to track the state changes itself.
	OfflineSince string `json:"offline_since,omitempty"`
}

type driveAttributes struct {
	Folder string `json:"folder"`
	Reason string `json:"reason,omitempty"`
}

// stateNotRunning is what the WhatsApp attribute reports when no session is
// wired at all. It sits in the same field as the whatsapp.State values, so it
// stays English the way they do: automations key off this attribute.
const stateNotRunning = "not running"

// Overall states of the status sensor.
const (
	statusSetupIncomplete = "setup incomplete"
	statusDriveMissing    = "drive not authorized"
	statusWhatsAppMissing = "whatsapp not linked"
	statusWhatsAppOffline = "whatsapp offline"
	statusDeliveryFailed  = "delivery failed"
	statusReady           = "ready"
)

// report renders the current state of the add-on.
func (b *Bridge) report(now time.Time) report {
	local := now.In(b.cfg.Location())
	current := period.For(local, b.cfg.RolloverDay)
	receipts := b.store.Receipts()

	doc := report{
		Period:   current.String(),
		Receipts: len(receipts),
		Drive:    onOff(b.driveAvailable()),
		DriveAttributes: driveAttributes{
			Folder: b.cfg.DriveFolderName,
			Reason: b.driveReason(),
		},
	}

	doc.PeriodAttributes = periodAttributes{
		Label:       current.Format("{MONTH} {YYYY}", b.cfg.Locale),
		Year:        current.Year,
		Month:       int(current.Month),
		RolloverDay: b.cfg.RolloverDay,
	}
	if receipt, ok := b.store.ReceiptFor(current.String()); ok {
		doc.PeriodAttributes.Archived = true
		doc.PeriodAttributes.Delivered = receipt.Status == store.StatusDelivered
		doc.PeriodAttributes.File = receipt.FileName
	}

	doc.WhatsApp, doc.WhatsAppAttributes = b.whatsappState()
	doc.LastDelivery, doc.LastDeliveryAttributes = b.deliveryState(receipts)
	doc.ReceiptsAttributes = receiptsAttributes{Receipts: b.history(receipts)}
	doc.Status, doc.StatusAttributes = b.statusState(receipts)

	return doc
}

func (b *Bridge) statusState(receipts []store.Receipt) (string, statusAttributes) {
	attributes := statusAttributes{
		Ready:    b.cfg.Ready(),
		Pending:  b.store.PendingCount(),
		Receipts: len(receipts),
		Missing:  []string{},
		Timezone: b.cfg.Timezone,
		Version:  b.version,
	}
	for _, check := range b.cfg.Checks() {
		if !check.OK {
			attributes.Missing = append(attributes.Missing, b.t.Render(check.Name))
		}
	}

	switch {
	case !attributes.Ready:
		return statusSetupIncomplete, attributes
	case !b.driveAvailable():
		return statusDriveMissing, attributes
	case !b.whatsappLinked():
		return statusWhatsAppMissing, attributes
	case !b.whatsappAvailable():
		return statusWhatsAppOffline, attributes
	case len(receipts) > 0 && receipts[0].Status != store.StatusDelivered:
		return statusDeliveryFailed, attributes
	default:
		return statusReady, attributes
	}
}

// deliveryState describes the most recently delivered receipt. A receipt that
// was archived but never forwarded leaves the timestamp unknown, and says so
// in the attributes of the most recent one instead.
func (b *Bridge) deliveryState(receipts []store.Receipt) (*string, deliveryAttributes) {
	if len(receipts) == 0 {
		return nil, deliveryAttributes{Recipient: b.cfg.WhatsAppRecipient}
	}

	latest := receipts[0]
	attributes := deliveryAttributes{
		Period:    latest.Period,
		Label:     b.label(latest.Period),
		File:      latest.FileName,
		Status:    string(latest.Status),
		Archived:  b.timestamp(latest.ArchivedAt),
		Recipient: b.cfg.WhatsAppRecipient,
		URL:       latest.DriveURL,
		Error:     latest.Error,
	}

	if latest.DeliveredAt == nil {
		return nil, attributes
	}
	delivered := b.timestamp(*latest.DeliveredAt)
	return &delivered, attributes
}

func (b *Bridge) history(receipts []store.Receipt) []receiptEntry {
	if len(receipts) > historyLimit {
		receipts = receipts[:historyLimit]
	}

	entries := make([]receiptEntry, 0, len(receipts))
	for _, receipt := range receipts {
		entry := receiptEntry{
			Period:   receipt.Period,
			Label:    b.label(receipt.Period),
			File:     receipt.FileName,
			Status:   string(receipt.Status),
			Archived: b.timestamp(receipt.ArchivedAt),
			URL:      receipt.DriveURL,
			Error:    receipt.Error,
		}
		if receipt.DeliveredAt != nil {
			entry.Delivered = b.timestamp(*receipt.DeliveredAt)
		}
		entries = append(entries, entry)
	}
	return entries
}

func (b *Bridge) whatsappState() (string, whatsappAttributes) {
	attributes := whatsappAttributes{
		State:     stateNotRunning,
		Recipient: b.cfg.WhatsAppRecipient,
	}
	if b.session == nil {
		return onOff(false), attributes
	}

	status := b.session.Status()
	attributes.State = string(status.State)
	attributes.Detail = b.t.Render(status.Detail)
	attributes.Phone = status.Phone
	attributes.Error = b.errorText(status)
	attributes.OfflineSince = b.timestamp(status.OfflineSince)

	return onOff(b.session.Available()), attributes
}

func (b *Bridge) driveAvailable() bool {
	return b.drive != nil && b.drive.Available()
}

func (b *Bridge) driveReason() string {
	if b.drive == nil {
		return b.t.T("stage.drive.unwired")
	}
	return b.t.Render(b.drive.Reason())
}

// errorText joins the explanation of a WhatsApp failure with whatever
// WhatsApp itself said, which is not ours to translate.
func (b *Bridge) errorText(status whatsapp.Status) string {
	hint := b.t.Render(status.ErrHint)
	switch {
	case hint == "":
		return status.Err
	case status.Err == "":
		return hint
	default:
		return hint + "\n" + status.Err
	}
}

func (b *Bridge) whatsappAvailable() bool {
	return b.session != nil && b.session.Available()
}

// whatsappLinked reports whether a phone is linked, whatever the socket is
// doing. A dropped socket is not an unlinked phone: it comes back by itself
// within seconds, many times a day, and only one of the two needs a QR code.
func (b *Bridge) whatsappLinked() bool {
	return b.session != nil && b.session.Status().Linked()
}

// label renders a period the way the rest of the add-on does.
func (b *Bridge) label(raw string) string {
	parsed, err := period.Parse(raw)
	if err != nil {
		return raw
	}
	return parsed.Format("{MONTH} {YYYY}", b.cfg.Locale)
}

// timestamp renders a local time the way Home Assistant expects one.
func (b *Bridge) timestamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(b.cfg.Location()).Format(time.RFC3339)
}

func onOff(ok bool) string {
	if ok {
		return "ON"
	}
	return "OFF"
}
