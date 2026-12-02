package lang

// english is the reference catalog. Every other language is checked against
// its key set, and a key missing elsewhere falls back to it. The panel lives
// in its own file: it is prose rather than one-liners.
var english = merge(englishCore, englishPanel)

var englishCore = map[string]string{
	// -----------------------------------------------------------------
	// Telegram commands. The name is what the user types; keeping it in
	// the catalog is what makes /resend and /reenviar the same command.
	// Telegram only allows a-z, 0-9 and _ in a command name.
	// -----------------------------------------------------------------
	"cmd.status.name": "status",
	"cmd.status.desc": "Show setup and pipeline status",
	"cmd.last.name":   "last",
	"cmd.last.desc":   "Show the most recent archived receipt",
	"cmd.period.name": "period",
	"cmd.period.desc": "Set the period of the pending receipt, e.g. /period 2026-09",
	"cmd.cancel.name": "cancel",
	"cmd.cancel.desc": "Discard the pending receipt",
	"cmd.resend.name": "resend",
	"cmd.resend.desc": "Send the last archived receipt again",
	"cmd.link.name":   "link",
	"cmd.link.desc":   "Link or re-link the WhatsApp session",
	"cmd.help.name":   "help",
	"cmd.help.desc":   "Show what this bot does",

	// -----------------------------------------------------------------
	// Telegram replies
	// -----------------------------------------------------------------
	"bot.help": `RentReport archives your rent receipts and forwards them to your landlord.

Send a photo, an image file or a PDF to this group and I will ask you to
confirm the rent period before anything leaves the device. Sending the receipt
as a file instead of a photo keeps the original quality.

Commands:
/status  setup and pipeline status
/last    most recent archived receipt
/period  set the period of the pending receipt, e.g. /period 2026-09
/cancel  discard the pending receipt
/resend  send the last archived receipt again
/link    link or re-link the WhatsApp session`,

	"bot.unknown_command": "I do not know that command. Send /help for the list.",
	"bot.chat_id": "Setup: this chat has ID %d.\n\n" +
		"Put it in the telegram_chat_id option of the add-on and restart it. Until then I ignore everything.",

	"bot.file.unsupported":  "I cannot archive this file: the format %s is not supported.\n\nSend a photo, an image file or a PDF.",
	"bot.file.heic":         "This is a HEIC file. It will be archived as is, but WhatsApp may not preview it. Sending it as a normal photo avoids that.",
	"bot.file.unknown_size": "unknown size",
	"bot.file.more":         "           %s (%s)\n",
	"bot.file.set":          "%s (%d files)",

	"bot.store_failed": "I could not store this receipt, so the buttons would not survive a restart. Send it again.",

	"bot.button.previous":      "◀ Previous month",
	"bot.button.next":          "Next month ▶",
	"bot.button.confirm":       "✅ Confirm",
	"bot.button.cancel":        "✖ Cancel",
	"bot.button.edit_caption":  "✏️ Edit caption",
	"bot.button.reset_caption": "↩ Original caption",

	"bot.expired.short": "This confirmation is no longer active.",
	"bot.expired.long":  "This confirmation is no longer active. Send the receipt again.",

	"bot.working.answer":  "Working on it",
	"bot.working.prompt":  "Working on %s …",
	"bot.cancelled.short": "Cancelled",
	"bot.cancelled.reply": "Cancelled.",
	"bot.cancelled.long":  "Cancelled. Nothing was uploaded or sent.",
	"bot.cancel.nothing":  "Nothing to cancel.",

	"bot.prompt.title":          "Rent receipt — %s\n\n",
	"bot.prompt.file":           "File:      %s (%s)\n",
	"bot.prompt.drive":          "Drive:     %s/%d\n",
	"bot.prompt.whatsapp":       "WhatsApp:  %s\n",
	"bot.prompt.caption":        "Caption:   %s\n",
	"bot.prompt.caption_edited": "Caption:   %s (edited)\n",
	"bot.prompt.from":           "From:      %s\n",
	"bot.prompt.replaces":       "\n⚠ A receipt for %s was already archived on %s. Confirming replaces it.\n",
	"bot.prompt.warning":        "\n⚠ %s\n",
	"bot.prompt.confirm":        "\nConfirm to archive it in Drive and forward it over WhatsApp.",

	"bot.caption.ask":         "Reply to this message with the WhatsApp caption for this receipt only. It currently reads:\n\n%s",
	"bot.caption.placeholder": "WhatsApp caption",
	"bot.caption.set":         "Caption changed for this receipt.",
	"bot.caption.reset":       "Original caption",

	"bot.process.download_failed": "Could not download the receipt from Telegram:\n%s",
	"bot.process.not_archived":    "Downloaded %s (%s), but nothing was uploaded or sent.\n\n%s",
	"bot.process.upload_failed":   "Google Drive upload failed, so nothing was sent over WhatsApp:\n%s",
	"bot.process.not_forwarded":   "Archived %s in Drive.\n%s\n\nIt was not forwarded: %s",
	"bot.process.delivery_failed": "Archived %s in Drive.\n%s\n\nWhatsApp delivery failed: %s\n" +
		"Use /resend to try again without uploading it twice.",
	"bot.process.done": "Done.\n\nArchived %s in Drive and sent to %s at %s.\n%s",

	"bot.period.usage":       "Use /period YYYY-MM, for example /period 2026-09.",
	"bot.period.usage_error": "%s. Use /period YYYY-MM, for example /period 2026-09.",
	"bot.period.nothing":     "No receipt is waiting for confirmation. Send one first.",
	"bot.period.set":         "Period set to %s.",

	"bot.resend.usage_error":     "%s. Use /resend YYYY-MM, or /resend on its own for the last one.",
	"bot.resend.none_for_period": "No receipt was archived for %s.",
	"bot.resend.not_in_drive":    "That receipt is not in Drive, so there is nothing to read back. Send it again instead.",
	"bot.resend.reading":         "Reading %s back from Drive …",
	"bot.resend.read_failed":     "Could not read the receipt back from Drive:\n%s",
	"bot.resend.delivery_failed": "WhatsApp delivery failed:\n%s",
	"bot.resend.sent":            "Sent %s to %s.",

	"bot.link.already": "WhatsApp is already linked. Unlink it from the RentReport panel first if you want to use another phone.",
	"bot.link.failed":  "Could not start the linking: %s",
	"bot.link.scan":    "Open the RentReport panel in Home Assistant and scan the QR code with WhatsApp on your phone (Settings, Linked devices).",

	"period.invalid":       "invalid period %q, expected YYYY-MM",
	"period.invalid_year":  "invalid year in period %q",
	"period.invalid_month": "invalid month in period %q",

	"bot.status.title":    "RentReport status\n\n",
	"bot.status.setup":    "Setup\n",
	"bot.status.pipeline": "\nPipeline\n",
	"bot.status.period":   "\nPeriod\n",
	"bot.status.now":      "  Now:     %s (%s)\n",
	"bot.status.current":  "  Current: %s (%s)\n",
	"bot.status.rollover": "  Rollover on day %d\n",
	"bot.status.pending":  "\nPending confirmations: %d\n",
	"bot.status.receipts": "Archived receipts: %d",
	"bot.status.drive":    "Google Drive",
	"bot.status.whatsapp": "WhatsApp",

	"bot.last.none":          "No receipt has been archived yet.",
	"bot.last.period":        "Last receipt: %s (%s)\n",
	"bot.last.file":          "File:      %s (%s)\n",
	"bot.last.archived":      "Archived:  %s\n",
	"bot.last.delivered":     "Delivered: %s\n",
	"bot.last.not_delivered": "Delivered: not yet\n",
	"bot.last.error":         "\nLast error: %s",

	"notify.unlinked": "WhatsApp is no longer linked: %s\n\n" +
		"Open the RentReport panel and scan the QR code. Receipts cannot be forwarded until then.",
	"notify.attention":    "The WhatsApp session needs attention: %s\n%s",
	"notify.relinked":     "WhatsApp is linked again. Receipts can be forwarded.",
	"notify.offline_long": "WhatsApp has been offline for %s, so receipts cannot be forwarded. Open the RentReport panel to check: if the phone unlinked the device, a new QR code has to be scanned.",
	"notify.back_online":  "WhatsApp is back online. Receipts can be forwarded again.",

	// -----------------------------------------------------------------
	// Pipeline stages. These are shown both on Telegram and on the panel,
	// so they have to say what to do about it.
	// -----------------------------------------------------------------
	"stage.drive.unwired":        "Google Drive archiving is not running.",
	"stage.drive.unavailable":    "Google Drive is not available.",
	"stage.drive.not_configured": "Google Drive is not configured: set google_client_id and google_client_secret in the add-on options.",
	"stage.drive.not_authorized": "Google Drive is not authorized yet. Open the RentReport panel and connect your Google account.",

	"stage.whatsapp.unwired":     "WhatsApp delivery is not running.",
	"stage.whatsapp.unavailable": "WhatsApp is not available.",
	"stage.whatsapp.starting":    "The WhatsApp session is still starting.",
	"stage.whatsapp.not_linked":  "WhatsApp is not linked yet. Open the RentReport panel and scan the QR code with WhatsApp on your phone.",
	"stage.whatsapp.offline":     "The WhatsApp session is offline; it reconnects on its own. Try again in a moment.",

	// -----------------------------------------------------------------
	// WhatsApp session
	// -----------------------------------------------------------------
	"wa.not_started":        "not started",
	"wa.opening_store":      "opening the session store",
	"wa.link_failed":        "could not start the linking",
	"wa.connecting":         "connecting",
	"wa.reconnecting":       "reconnecting",
	"wa.unlinked":           "unlinked",
	"wa.scan_qr":            "scan the QR code with WhatsApp on your phone",
	"wa.linked":             "linked",
	"wa.qr_expired":         "the QR code expired, start the linking again",
	"wa.link_not_completed": "the linking did not go through, try again",
	"wa.connected":          "connected",
	"wa.offline":            "offline, reconnecting",
	"wa.phone_unlinked":     "the phone unlinked this device",
	"wa.replaced":           "another client took over the session",
	"wa.outdated":           "WhatsApp considers this client outdated",
	"wa.banned":             "WhatsApp temporarily banned this number",

	"wa.err.logged_out": "WhatsApp closed the session: %s",
	"wa.err.replaced":   "This session was opened somewhere else. Restart the add-on to take it back.",
	"wa.err.outdated":   "Update the add-on: WhatsApp refuses to talk to this version.",

	// -----------------------------------------------------------------
	// Telegram worker
	// -----------------------------------------------------------------
	"tg.not_started": "not started",
	"tg.disabled":    "disabled, no bot token configured",
	"tg.connecting":  "connecting",
	"tg.connected":   "connected as @%s",
	"tg.stopped":     "stopped",

	// -----------------------------------------------------------------
	// Setup checks
	// -----------------------------------------------------------------
	"check.token.name":  "Telegram bot token",
	"check.token.set":   "Set.",
	"check.token.unset": "Not set. Create a bot with @BotFather and paste its token.",

	"check.chat.name":  "Telegram chat",
	"check.chat.set":   "Listening to chat %d.",
	"check.chat.unset": "Not set. Add the bot to your private group; the log will report the chat ID of any message it receives.",

	"check.google.name":      "Google OAuth client",
	"check.google.set":       "Set. Authorization is completed from this panel.",
	"check.google.unset":     "Not set. Create a Desktop app OAuth client with the drive.file scope.",
	"check.google.no_id":     "Client ID is missing.",
	"check.google.no_secret": "Client secret is missing.",

	"check.recipient.name":    "WhatsApp recipient",
	"check.recipient.set":     "Receipts will be sent to %s.",
	"check.recipient.unset":   "Not set. Use the international format, for example +5491122334455.",
	"check.recipient.invalid": "%q is not a valid international phone number.",

	"check.timezone.name":   "Time zone",
	"check.timezone.ok":     "%s",
	"check.timezone.failed": "%q could not be loaded, falling back to UTC.",

	// -----------------------------------------------------------------
	// Home Assistant bridge
	// -----------------------------------------------------------------
	"mqtt.not_started":  "not started",
	"mqtt.disabled":     "disabled in the add-on options",
	"mqtt.stopped":      "stopped",
	"mqtt.connecting":   "connecting",
	"mqtt.waiting":      "waiting for a broker",
	"mqtt.connected":    "connected",
	"mqtt.reconnecting": "reconnecting",

	// -----------------------------------------------------------------
	// Home Assistant entities. Only the displayed names are translated:
	// the states are identifiers automations key off, and stay English.
	// -----------------------------------------------------------------
	"entity.status":        "Status",
	"entity.period":        "Current period",
	"entity.last_delivery": "Last delivery",
	"entity.receipts":      "Receipts",
	"entity.whatsapp":      "WhatsApp",
	"entity.drive":         "Google Drive",
	"entity.model":         "Rent receipt pipeline",
	"entity.unit":          "receipts",
}
