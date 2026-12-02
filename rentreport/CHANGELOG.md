# Changelog

## 0.9.0

The WhatsApp caption can be changed for one receipt, before it is sent.

- The confirmation shows the caption that will go out with the receipt.
- ✏️ Edit caption asks for a new one; replying to the confirmation does the
  same. It applies to that receipt only, may use the same placeholders as
  `whatsapp_caption`, and ↩ Original caption goes back to the configured one.
- `/resend` repeats the caption the receipt was sent with.

## 0.8.0

A receipt can be more than one photo.

- Photos or files sent together as an album are one receipt: one
  confirmation, archived and forwarded as a whole. Each file is named after
  the template with its page number, `2026-09 - Rent (1).jpg`,
  `2026-09 - Rent (2).jpg`, and WhatsApp gets them in the order they were sent,
  with the caption on the first. A single photo keeps the plain name.
- Fixed: an album used to open one confirmation per photo, all under the same
  file name, so confirming them left only the last photo in Drive.
- Sending a period again replaces all of its files. Pages the new receipt no
  longer has go to the Drive trash, like a receipt resent in another format.
- `/resend` and `/last` cover every file of the receipt.
- A file in an album that cannot be archived, such as a text file next to a
  PDF, is turned down on its own; the rest of the album goes through.

## 0.7.0

The WhatsApp session looks after itself, and tells you when it cannot.

- A watchdog forces a reconnect once the session has been unreachable for five
  minutes. whatsmeow recovers on its own within seconds many times a day and is
  left alone; this only steps in when it does not, such as a first connection
  that failed before the network was up, or a backoff grown longer than the
  outage it was waiting out.
- A Telegram warning when the session has been unusable for longer than
  `whatsapp_alert_hours` (default 6, `0` switches it off), and a message when it
  comes back. Until now a session going offline was never reported, on the
  grounds that it reconnects by itself — true of a two second gap, not of a
  five hour one, and the failure would only surface on rent day.
- The status entity tells a dropped socket apart from an unlinked phone:
  `whatsapp offline` against `whatsapp not linked`. They need different
  reactions and only one of them needs a QR code scanned. A five second
  reconnect used to report the phone as unlinked.
- The WhatsApp entity carries `offline_since`, so an automation can act on the
  length of an outage without tracking the state changes itself.
- Fixed: a session that was already unlinked when the add-on started was never
  reported, because the notification required a previously working session and
  the Telegram bot was not wired up yet at that point.

## 0.6.0

The add-on speaks Spanish. Everything a person reads — the Telegram bot, the
Ingress panel, the entity names and the add-on options themselves — follows the
`locale` option, which until now only decided the names of the months.

- Spanish command names: `/estado`, `/ultimo`, `/periodo`, `/cancelar`,
  `/reenviar`, `/vincular`, `/ayuda`. The command menu shows the configured
  language, but **both languages are always accepted**, so changing the option
  does not break what you are used to typing.
- The panel, the setup checklist, the confirmation prompt, the buttons and the
  error messages are translated. Entity *names* are too; the entity IDs and the
  state values stay English, because automations key off them.
- The Configuration tab of the add-on shows each option named and explained in
  the language of the Home Assistant user.
- An unknown `locale` falls back to English and says so in the log rather than
  leaving the panel blank.
- The log stays English whatever the option says: it is what gets pasted into
  an issue.
- Fixed: a Home Assistant restart arriving while the add-on was shutting down
  could leave the entities marked available with nothing behind them.

## 0.5.0

The add-on now reports itself to Home Assistant. Six entities appear on their
own under a RentReport device, so the rent shows up on a dashboard and can
drive automations.

- MQTT discovery, with the broker credentials read from the Supervisor. The
  Mosquitto add-on needs nothing but to be installed; `mqtt_host` points at an
  external broker instead, and `mqtt_enabled` turns the whole thing off.
- Entities: overall status, current period, last delivery, receipt count,
  WhatsApp connectivity and Google Drive authorization. The current period
  knows whether its receipt is already archived and delivered, which is what a
  reminder automation needs.
- The whole device lives in one retained topic, so an update costs a single
  message. Nothing is published while nothing changes.
- The entities go unavailable when the add-on stops, through a will message if
  it stops the hard way, and are published again after a Home Assistant
  restart, a broker restart or a reinstall.
- A missing or unreachable broker only costs the entities; receipts keep being
  archived and forwarded, and the panel says what is wrong.
- The MQTT client is written against the 3.1.1 wire format rather than pulled
  in as a dependency: it publishes, subscribes and reconnects, and nothing
  else.
- The panel has a Home Assistant section, and `/health` reports the broker.
- Documentation: the entity table, a ready-made Markdown card, a reminder
  automation and the recorder exclusion for the receipt list.

## 0.4.0

The pipeline is complete: a receipt confirmed on Telegram is archived in
Google Drive and forwarded over WhatsApp from your own number.

- WhatsApp through whatsmeow, linked as a companion device like WhatsApp Web.
  No business account, no templates, no per-conversation fee. The session is
  stored in `/data/whatsapp.db`; SQLite is the pure Go driver, so the binary
  stays static and CGO free.
- The panel shows the pairing QR code and reloads itself while one is on
  screen, since WhatsApp rotates the code every few seconds. `/link` starts
  the same flow from Telegram.
- Images are sent as photos, with their dimensions and a preview thumbnail
  built with the standard library. PDFs and anything undecodable go as
  documents. PNG receipts are converted to JPEG.
- A session that breaks — the phone unlinks the device, or WhatsApp closes it
  — is reported on Telegram, not just in the log, and the panel offers a new
  QR code straight away.
- `/resend [YYYY-MM]` sends an archived receipt again by reading the bytes
  back from Drive, so nothing is ever uploaded twice.
- The recipient is checked against WhatsApp before the first send, so a
  number that is not on WhatsApp is reported instead of silently swallowed.

## 0.3.0

Google Drive archiving is live: a confirmed receipt is uploaded and the panel
links to it. WhatsApp is still a placeholder, so delivery stops after the
upload.

- OAuth 2.0 installed-application flow with PKCE, completed from the Ingress
  panel: open the consent screen, paste back the address the browser failed to
  load. The refresh token is stored in `/data/google_token.json`, readable
  only by the add-on, and renewed automatically.
- `drive_folder_name` accepts a nested path, for example `Documents/Rent`.
  Each level is created in Drive and the year is added inside it.
- Folder IDs are remembered in `/data`, so moving or renaming the folder in
  the Drive web UI does not break anything. A folder that was really deleted
  is created again; a network failure never creates a duplicate.
- Re-archiving a period replaces the file instead of adding a second one. A
  receipt re-sent in another format moves the previous one to the Drive trash.
- Panel: connect, test the connection and forget the authorization. The test
  creates the folder of the current year and links to it.
- The Telegram confirmation and `/status` now say exactly why a stage cannot
  run instead of "not wired up yet".
- An authorization Google rejected is reported as such, on the panel and in
  `/health`, pointing at the fix.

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
