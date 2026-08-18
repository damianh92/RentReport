# Changelog

## 0.2.0

Telegram intake is live: receipts are received, confirmed and downloaded.
Google Drive and WhatsApp are still placeholders, so a confirmed receipt stops
after the download.

- Minimal Bot API client with long polling, no third party dependencies. The
  bot token is redacted from transport errors so it never reaches the log.
- Accepts photos, image files and PDFs. Photos use the largest rendition;
  HEIC files are accepted with a warning that WhatsApp may not preview them.
- Confirmation flow with inline buttons: change the period one month back or
  forward, confirm, or cancel. Nothing leaves the device until Confirm is
  pressed, and a double tap cannot run the pipeline twice.
- Commands: /status, /last, /period, /cancel, /resend, /link and /help.
- Messages from any chat other than `telegram_chat_id` are ignored. While the
  option is unset the bot reports the chat ID once per chat so it can be
  copied into the configuration.
- Pending confirmations and the receipt history persist in `/data/state.json`,
  so buttons keep working across restarts and updates. The polling offset is
  persisted too, so a restart neither replays nor drops messages.
- Confirmations older than 24 hours are pruned.
- The panel now shows the Telegram worker state and the archived receipts
  table.

## 0.1.0

First milestone: the add-on builds, installs and boots on Home Assistant OS.

- Add-on skeleton for `aarch64` with a static, CGO-free Go binary.
- Options loading and validation from `/data/options.json`.
- Ingress panel showing the setup checklist and the resolved rent period.
- Rent period rule: from `rollover_day` (default 28) on, a receipt counts for
  the next month, clamped to the length of the month.
- Time zone aware period resolution, with the tz database embedded in the
  binary.

Telegram intake, Google Drive archiving, WhatsApp delivery and the MQTT
entities are not implemented yet.
