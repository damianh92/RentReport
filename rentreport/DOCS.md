# RentReport

Receive a rent receipt on Telegram, archive it in Google Drive under a
date-based name, and forward it over WhatsApp from your personal number.

Everything runs in a single static Go binary (no browser, no Node) so the
add-on idles at roughly 50 MB of RAM on a Raspberry Pi 5.

## Setup

Three one-time steps are required before the add-on can do anything. The
**RentReport** panel in the sidebar shows which ones are still pending.

### 1. Telegram bot

1. Talk to [@BotFather](https://t.me/BotFather) and run `/newbot`. Copy the
   token into the `telegram_token` option.
2. **Disable privacy mode** — this step is easy to miss and nothing works
   without it. Run `/setprivacy`, pick your bot, choose **Disable**.

   With privacy mode on (the default), a bot in a group only receives
   commands and replies aimed at it. Photos posted to the group never reach
   it.
3. Create a private group and add the bot to it. If the bot was already a
   member before you disabled privacy mode, **remove it and add it again** —
   the setting is applied when the bot joins.
4. Post any message in the group. The add-on log prints the chat ID it saw;
   copy that number into `telegram_chat_id`. Messages from any other chat are
   ignored.

### 2. Google Drive

1. In the [Google Cloud Console](https://console.cloud.google.com/), create a
   project and enable the **Google Drive API**.
2. On the OAuth consent screen, add the `.../auth/drive.file` scope and set
   the publishing status to **In production**.

   This matters: while the app stays in *Testing*, Google expires the refresh
   token after 7 days and you have to re-authorize every week. `drive.file` is
   a non-sensitive scope, so moving to production needs no Google review.
3. Create an **OAuth client ID** of type **Desktop app**. Copy the client ID
   and client secret into `google_client_id` and `google_client_secret`.
4. Open the RentReport panel and follow the authorization link. Google will
   redirect to a `http://127.0.0.1:...` URL that fails to load — that is
   expected. Copy the `code=...` value out of the address bar and paste it
   into the panel.

Do not use a service account: service accounts have no storage quota of their
own, and uploads into a folder on your personal Drive fail with
`storageQuotaExceeded`.

The add-on creates its own folder tree (`drive_folder_name/<year>/`) because
the `drive.file` scope only grants access to files the app itself created.

### 3. WhatsApp

Open the RentReport panel and scan the QR code with
**WhatsApp → Settings → Linked devices**. The add-on links as a companion
device, exactly like WhatsApp Web, so messages are sent from your personal
number.

The session is stored in `/data` and survives restarts and add-on updates. It
breaks if you unlink the device manually or if your phone stays offline for
about two weeks; the add-on notices and notifies you on Telegram.

## Options

| Option | Description |
| --- | --- |
| `telegram_token` | Bot token from @BotFather. |
| `telegram_chat_id` | ID of the group the bot listens to. Any other chat is ignored. |
| `google_client_id` | OAuth client ID (Desktop app). |
| `google_client_secret` | OAuth client secret. |
| `drive_folder_name` | Root folder created in Drive. Receipts go into `<folder>/<year>/`. |
| `filename_template` | Receipt file name, without extension. See placeholders below. |
| `whatsapp_recipient` | Landlord's number in international format, e.g. `+5491122334455`. |
| `whatsapp_caption` | Caption sent with the receipt. Same placeholders. |
| `rollover_day` | From this day of the month on, a receipt counts for the *next* month. Default `28`. |
| `timezone` | Time zone used to decide the period, e.g. `America/Argentina/Buenos_Aires`. |
| `locale` | Language of month names in templates: `en` or `es`. |
| `log_level` | `trace`, `debug`, `info`, `warning` or `error`. |

### Template placeholders

| Placeholder | Example |
| --- | --- |
| `{YYYY}` | `2026` |
| `{YY}` | `26` |
| `{MM}` | `09` |
| `{M}` | `9` |
| `{MONTH}` | `September` / `septiembre` |
| `{MON}` | `Sep` / `sep` |

### How the period is chosen

Rent is often paid a few days in advance, so a receipt uploaded on 29
September is assumed to cover **October**, not September:

```
local day < rollover_day  ->  current month
local day >= rollover_day ->  next month
```

The threshold is clamped to the length of the month, so `rollover_day: 31`
still triggers on 28 February. The resolved period is always shown in the
Telegram confirmation and can be overridden before anything is uploaded.

## Using it

Send a photo, an image file or a PDF to the group. The bot replies with a
confirmation showing the period it resolved, the file name it will archive and
the recipient, plus four buttons:

```
◀ Previous month     Next month ▶
✅ Confirm           ✖ Cancel
```

Nothing is uploaded or sent until Confirm is pressed. Confirmations stay
actionable for 24 hours and survive add-on restarts.

### Commands

| Command | Effect |
| --- | --- |
| `/status` | Setup checklist, pipeline state and the current period. |
| `/last` | The most recent archived receipt with its Drive link. |
| `/period YYYY-MM` | Set the period of the receipt waiting for confirmation. |
| `/cancel` | Discard the receipt waiting for confirmation. |
| `/resend` | Send the last archived receipt again. |
| `/link` | Link or re-link the WhatsApp session. |
| `/help` | What the bot does. |

## Status

Milestone 2. Telegram intake, the confirmation flow and the receipt history
work. Google Drive archiving and WhatsApp delivery are still placeholders: a
confirmed receipt is downloaded and then reported as not forwarded. The MQTT
entities land with the last milestone.
