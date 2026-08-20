package lang

// englishPanel holds the Ingress panel, which is mostly a setup walkthrough.
// Values rendered with the "th" template function may carry markup of their
// own; everything else is escaped as usual.
var englishPanel = map[string]string{
	"panel.lang":   "en",
	"panel.title":  "RentReport",
	"panel.uptime": "up %s",
	"panel.lede":   "Receive rent receipts on Telegram, archive them in Google Drive and forward them over WhatsApp.",
	"panel.footer": "The Documentation tab has the entity list and a ready-made dashboard card.",

	"panel.ready":     "<strong>Configuration complete.</strong> A receipt you confirm on Telegram is archived in Google Drive and forwarded over WhatsApp.",
	"panel.not_ready": "<strong>Setup incomplete.</strong> Fill in the missing options on the add-on Configuration tab, then restart the add-on.",

	"panel.section.setup":    "Setup",
	"panel.section.telegram": "Telegram",
	"panel.section.google":   "Google Drive",
	"panel.section.whatsapp": "WhatsApp",
	"panel.section.hass":     "Home Assistant",
	"panel.section.period":   "Current period",
	"panel.section.receipts": "Archived receipts",

	"panel.telegram.pending": "%d confirmation(s) awaiting a reply",

	"panel.google.not_configured": "Not configured",
	"panel.google.setup_hint": "Create a <strong>Desktop app</strong> OAuth client with the <code>drive.file</code> scope, " +
		"then put its ID and secret in <code>google_client_id</code> and <code>google_client_secret</code> " +
		"on the Configuration tab and restart the add-on. The Documentation tab has the walkthrough.",
	"panel.google.connected":       "Connected",
	"panel.google.connected_since": "Connected since %s",
	"panel.google.stored_in":       "Receipts are stored in <code>%s</code>",
	"panel.google.test":            "Test connection",
	"panel.google.forget":          "Forget authorization",
	"panel.google.another":         "Connect a different Google account",
	"panel.google.not_authorized":  "Not authorized yet",
	"panel.google.own_files_only":  "The add-on only ever sees the files it creates itself.",
	"panel.google.step_consent": `<a class="authorize" href="%s" target="_blank" rel="noopener">Open the Google consent screen</a> ` +
		"and pick the account that owns the Drive.",
	"panel.google.step_approve": "Approve the access. The browser then fails to open an address on <code>127.0.0.1</code> " +
		"&mdash; that is expected, nothing is listening there.",
	"panel.google.step_paste": "Copy the whole address out of the browser bar and paste it below.",
	"panel.google.connect":    "Connect",
	"panel.google.no_link":    "The authorization link could not be built. Check the OAuth client settings.",

	"panel.whatsapp.not_running": "The WhatsApp session is not running.",
	"panel.whatsapp.linked_hint": "Receipts are sent from your own number, like WhatsApp Web.",
	"panel.whatsapp.link_hint":   "Link your phone to forward receipts.",
	"panel.whatsapp.qr_alt":      "WhatsApp pairing code",
	"panel.whatsapp.qr_hint": "On your phone: WhatsApp &rarr; Settings &rarr; Linked devices &rarr; Link a device.<br>" +
		"The code rotates every few seconds; this page reloads on its own.",
	"panel.whatsapp.unlink":    "Unlink this device",
	"panel.whatsapp.show_code": "Show a pairing code",

	"panel.hass.not_running":  "The Home Assistant entities are not running.",
	"panel.hass.disabled":     "Entities are switched off. Set <code>mqtt_enabled</code> to true on the Configuration tab to publish them.",
	"panel.hass.published":    "%d entities published over MQTT discovery.",
	"panel.hass.published_at": "%d entities published over MQTT discovery, last update %s.",
	"panel.hass.waiting":      "Receipts are unaffected: only the entities are waiting.",

	"panel.period.local_time":    "Local time",
	"panel.period.period":        "Period",
	"panel.period.rollover":      "Rollover day",
	"panel.period.rollover_hint": "&mdash; from this day on, a receipt counts for the next month",
	"panel.period.folder":        "Drive folder",
	"panel.period.filename":      "File name",
	"panel.period.caption":       "WhatsApp caption",
	"panel.period.recipient":     "Recipient",
	"panel.period.not_set":       "not set",

	"panel.table.period":    "Period",
	"panel.table.file":      "File",
	"panel.table.archived":  "Archived",
	"panel.table.delivered": "Delivered",
	"panel.table.status":    "Status",
	"panel.receipts.empty":  "Nothing archived yet. Send a receipt to the Telegram group to get started.",

	"panel.receipt.archived":  "archived",
	"panel.receipt.delivered": "delivered",
	"panel.receipt.failed":    "failed",

	"panel.notice.open_drive":  "Open the folder in Drive",
	"panel.notice.form_failed": "The form could not be read.",
	"panel.notice.scan":        "Scan the QR code below with WhatsApp on your phone: Settings, Linked devices, Link a device.",
	"panel.notice.unlinked":    "The phone was unlinked. Scan the new QR code to link one again.",
	"panel.notice.connected":   "Google Drive is connected. Receipts confirmed in Telegram are archived from now on.",
	"panel.notice.forgotten": "The stored authorization was deleted. Files already in Drive are untouched; " +
		"remove the app from your Google account page to revoke its access as well.",
	"panel.notice.drive_ok": "Drive is reachable and %s/%d is ready.",
}
