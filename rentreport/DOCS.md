# RentReport

Receive a rent receipt on Telegram, archive it in Google Drive under a
date-based name, and forward it over WhatsApp from your personal number.

Everything runs in a single static Go binary — no browser, no Node — so the
add-on idles at roughly 35 MB of RAM with the WhatsApp session up.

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
   expected, nothing is listening there. Copy the **whole address** out of the
   browser bar and paste it into the panel; the add-on takes the code out of
   it. The code is single use and expires within minutes.
5. Press **Test connection** on the panel. It creates the folder of the
   current year and links to it, which exercises the token, the folder tree
   and the Drive permissions in one go.

Do not use a service account: service accounts have no storage quota of their
own, and uploads into a folder on your personal Drive fail with
`storageQuotaExceeded`.

### Where the receipts end up

`drive_folder_name` may name a single folder or a nested path:

```
drive_folder_name: Documents/Rent/Receipts
```

Each level becomes one Drive folder, and the year is added inside:
`Documents/Rent/Receipts/2026/2026-09 - Rent.jpg`.

The add-on always creates that tree itself, because the `drive.file` scope
only grants access to files the app created. A folder you made by hand is
invisible to it, even when the name matches — it would quietly create a second
folder with the same name next to yours.

So work the other way round: let the add-on create the folder the first time,
then **move it wherever you like in Drive**. The resolved folder IDs are
remembered in `/data`, so moving or renaming the folder in the Drive web UI
does not break anything. If you delete the folder, the add-on notices and
creates it again.

Re-archiving a period replaces the file that is already there instead of
piling up duplicates. If the same period is re-sent in another format, the
previous file is moved to the Drive trash, where it can still be recovered.

**Forget authorization** on the panel deletes the stored token so you can
connect another account. It does not touch the files already in Drive, and it
does not revoke the access at Google — do that from
[your account permissions](https://myaccount.google.com/permissions).

### 3. WhatsApp

Open the RentReport panel. If no phone is linked it shows a QR code straight
away; otherwise press **Show a pairing code**. Scan it with
**WhatsApp → Settings → Linked devices → Link a device**.

The add-on links as a companion device, exactly like WhatsApp Web, so the
receipt reaches the landlord from your personal number. No business account,
no message templates, no per-conversation fee.

The code rotates every few seconds and the panel reloads itself while one is on
screen. `/link` on Telegram starts the same flow, but the code can only be
shown on the panel — it has to be scanned by the phone WhatsApp runs on.

The session is stored in `/data/whatsapp.db` and survives restarts and add-on
updates. It breaks if you unlink the device from the phone, or if the phone
stays offline for about two weeks. The add-on notices and tells you on
Telegram, and offers a new QR code on the panel.

Your phone has to come online now and then for a companion device to keep
working; that is a WhatsApp rule, not an add-on limitation.

## Options

| Option | Description |
| --- | --- |
| `telegram_token` | Bot token from @BotFather. |
| `telegram_chat_id` | ID of the group the bot listens to. Any other chat is ignored. |
| `google_client_id` | OAuth client ID (Desktop app). |
| `google_client_secret` | OAuth client secret. |
| `drive_folder_name` | Folder created in Drive, optionally a nested path such as `Documents/Rent`. Receipts go into `<path>/<year>/`. |
| `filename_template` | Receipt file name, without extension. See placeholders below. |
| `whatsapp_recipient` | Landlord's number in international format, e.g. `+5491122334455`. |
| `whatsapp_caption` | Caption sent with the receipt. Same placeholders. |
| `whatsapp_alert_hours` | Warn over Telegram once the session has been offline this long. Default `6`, `0` switches it off. See below. |
| `mqtt_enabled` | Publish the Home Assistant entities. Default `true`. |
| `mqtt_host` | Broker host. Leave empty to use the one Home Assistant hands out. |
| `mqtt_port` | Broker port. Leave at `0` for `1883`, or `8883` with TLS. |
| `mqtt_username` | Broker user, only needed with `mqtt_host`. |
| `mqtt_password` | Broker password, only needed with `mqtt_host`. |
| `rollover_day` | From this day of the month on, a receipt counts for the *next* month. Default `28`. |
| `timezone` | Time zone used to decide the period, e.g. `America/Argentina/Buenos_Aires`. |
| `locale` | Language of everything you read: `en` or `es`. See below. |
| `log_level` | `trace`, `debug`, `info`, `warning` or `error`. |

### Language

`locale` chooses the language of the Telegram bot, the RentReport panel, the
setup checklist, the names of the Home Assistant entities and the month names
in templates. Nothing else has to be configured.

Three things deliberately stay English whatever it says:

- **The add-on log.** It is what gets pasted into a bug report.
- **Entity IDs and state values** — `sensor.rentreport_status` is always
  `ready` or `delivery failed`. Automations and dashboard cards key off them,
  so translating them would break your setup the day you changed the option.
- **Errors coming from Google, WhatsApp or Telegram.** The sentence around
  them is translated; the message they sent is passed through as it arrived.

The **Configuration** tab names and explains each option in the language of the
Home Assistant user, which is separate from this option.

### Keeping the WhatsApp session alive

The add-on holds a permanent connection as a linked companion device, the same
way WhatsApp Web does. That connection is what keeps the phone from dropping the
device: WhatsApp unlinks a companion that has not connected for around two
weeks, so the add-on being up is all that is needed. Sending a message once a
month is not.

The socket itself is not stable, and does not need to be. It drops and comes
back within seconds, several times a day — that is normal, and the log says so:

```
ERROR Error reading from websocket: EOF
INFO  whatsapp session state=offline detail="offline, reconnecting"
INFO  whatsapp session state=linked  detail=connected
```

Those gaps are never reported. Two things cover the cases that are not routine:

- After five minutes down, a watchdog forces a reconnect. whatsmeow retries on
  its own first; this is the net for a first connection that failed before the
  network was up, or a retry backoff that grew longer than the outage.
- After `whatsapp_alert_hours` down, the bot sends a Telegram warning, once per
  outage, and another message when the session comes back. Set it to `0` to
  switch that off.

The point of the warning is timing. Sending a receipt is a monthly job, so a
session that broke in week one would otherwise be discovered on rent day. Six
hours still leaves more than a week to fix it before the phone unlinks the
device.

If the phone *has* unlinked it, reconnecting cannot help and the panel asks for
a new QR code. `sensor.rentreport_status` distinguishes the two: `whatsapp
offline` is the socket and fixes itself, `whatsapp not linked` needs you. The
WhatsApp entity also carries an `offline_since` attribute if you would rather
write your own automation than use the Telegram warning.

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
confirmation showing the period it resolved, the file name it will archive,
the recipient and the caption, plus these buttons:

```
◀ Previous month     Next month ▶
✏️ Edit caption
✅ Confirm           ✖ Cancel
```

To say something different with one receipt, press ✏️ Edit caption and reply
with the new text, or simply reply to the confirmation. The change applies to
that receipt only; `whatsapp_caption` stays as it is for the next one. The
same placeholders work, and ↩ Original caption, which appears once the text is
edited, goes back to the configured one. `/resend` repeats the caption the
receipt was sent with.

Nothing is uploaded or sent until Confirm is pressed. Confirmations stay
actionable for 24 hours and survive add-on restarts.

A receipt that takes more than one photo, front and back for instance, is sent
as an album: select the photos together in Telegram. They get one
confirmation, and each file is archived under the template name with its page
number, `2026-09 - Rent (1).jpg`, `2026-09 - Rent (2).jpg`. Photos sent one by
one, as separate messages, are separate receipts.

### Commands

| English | Spanish | Effect |
| --- | --- | --- |
| `/status` | `/estado` | Setup checklist, pipeline state and the current period. |
| `/last` | `/ultimo` | The most recent archived receipt with its Drive link. |
| `/period YYYY-MM` | `/periodo YYYY-MM` | Set the period of the receipt waiting for confirmation. |
| `/cancel` | `/cancelar` | Discard the receipt waiting for confirmation. |
| `/resend [YYYY-MM]` | `/reenviar [YYYY-MM]` | Send an archived receipt again, read back from Drive. Without an argument, the most recent one. |
| `/link` | `/vincular` | Link or re-link the WhatsApp session. |
| `/help` | `/ayuda` | What the bot does. |

**Both columns always work**, whatever `locale` says. Only the menu Telegram
offers follows the option, so changing it does not break what you are used to
typing. The Spanish names carry no accents because Telegram does not allow
them in a command.

### How a receipt is sent

Images are sent as photos, with the dimensions and a small preview so the chat
shows the receipt rather than a file card. Anything the add-on cannot decode —
a PDF, or a HEIC photo — is sent as a document with the file name as the
title. PNG receipts are converted to JPEG, which is what WhatsApp previews
reliably.

The photos of an album are sent in the order they were sent to the group,
with the caption on the first one only.

If delivery fails but the upload worked, the receipt stays in Drive and
`/resend` sends it again, every file of it, by reading the bytes back from
Drive. Nothing is ever uploaded twice.

## Home Assistant entities

The add-on publishes itself over MQTT discovery, so the entities appear on
their own under a **RentReport** device. Nothing has to be added to
`configuration.yaml`.

You need an MQTT broker. The **Mosquitto broker** add-on is the usual one: install
it, start it, and RentReport picks up the credentials from the Supervisor by
itself. Point `mqtt_host` at your own broker if you already run one, or set
`mqtt_enabled` to false to publish nothing.

The entity IDs below never change. Their displayed names follow `locale`, and
so do the attributes meant to be read by a person — `label`, `detail`,
`reason`. The **states do not**: they are identifiers, and an automation or a
dashboard card that keys off `ready` keeps working when you switch language.

| Entity | State | Useful attributes |
| --- | --- | --- |
| `sensor.rentreport_status` | `ready`, `setup incomplete`, `drive not authorized`, `whatsapp not linked`, `whatsapp offline` or `delivery failed` | `missing`, `pending`, `receipts` |
| `sensor.rentreport_current_period` | `2026-09` | `label`, `archived`, `delivered`, `rollover_day` |
| `sensor.rentreport_last_delivery` | Timestamp of the last forwarded receipt, unknown until there is one | `period`, `file`, `url`, `status`, `error` |
| `sensor.rentreport_receipts` | Number of archived receipts | `receipts`: the last 24, with period, file, status and Drive link |
| `binary_sensor.rentreport_whatsapp` | Connectivity of the WhatsApp session | `state`, `detail`, `phone`, `offline_since` |
| `binary_sensor.rentreport_google_drive` | Whether Drive is authorized | `folder`, `reason` |

`whatsapp offline` and `whatsapp not linked` are deliberately separate states.
The socket dropping is routine and fixes itself within seconds; an unlinked
phone needs a QR code scanned. Alert on the second one, not the first — or on
`offline_since` on the WhatsApp entity, which is when the current outage began
and is empty while the session works.

Everything is published to a single retained topic, `rentreport/state`, so an
update costs one message rather than a dozen. The entities go unavailable when
the add-on stops, and come back on their own after a Home Assistant restart, a
broker restart or a reinstall.

`sensor.rentreport_receipts` carries the receipt list as an attribute. It only
changes when a receipt is archived, but the recorder stores every attribute on
every state change, so it is worth excluding from the database:

```yaml
# configuration.yaml
recorder:
  exclude:
    entities:
      - sensor.rentreport_receipts
```

### A dashboard card

Add a **Markdown** card and paste this in:

```jinja
## Rent

**{{ state_attr('sensor.rentreport_current_period', 'label') }}** —
{% if is_state_attr('sensor.rentreport_current_period', 'delivered', true) %}
sent ✅
{% elif is_state_attr('sensor.rentreport_current_period', 'archived', true) %}
archived, not sent ⚠️
{% else %}
pending ⏳
{% endif %}

- Status: {{ states('sensor.rentreport_status') }}
- WhatsApp: {{ 'linked' if is_state('binary_sensor.rentreport_whatsapp', 'on') else 'not linked' }}
- Drive: {{ 'connected' if is_state('binary_sensor.rentreport_google_drive', 'on') else 'not authorized' }}
- Last delivery: {{ states('sensor.rentreport_last_delivery') }}

| Period | File | Status |
| --- | --- | --- |
{% for receipt in state_attr('sensor.rentreport_receipts', 'receipts')[:6] -%}
| {{ receipt.label }} | [{{ receipt.file }}]({{ receipt.url }}) | {{ receipt.status }} |
{% endfor %}
```

### An automation that reminds you

`sensor.rentreport_current_period` knows whether this month's receipt is
already in, which is all a reminder needs:

```yaml
automation:
  - alias: Rent receipt reminder
    triggers:
      - trigger: time
        at: "20:00:00"
    conditions:
      - condition: template
        value_template: "{{ now().day >= 3 }}"
      - condition: state
        entity_id: sensor.rentreport_current_period
        attribute: delivered
        state: false
    actions:
      - action: notify.mobile_app
        data:
          message: >-
            The receipt for
            {{ state_attr('sensor.rentreport_current_period', 'label') }}
            has not been sent yet.
```

## Status

Feature complete. A receipt confirmed on Telegram is archived in Google Drive
and forwarded over WhatsApp from your own number, the add-on reports itself to
Home Assistant as MQTT entities, and everything you read is available in
English and Spanish.

Because sending a receipt is a monthly job, the part that needs watching is the
WhatsApp session between one month and the next: it reconnects on its own, a
watchdog steps in when it does not, and the bot warns you over Telegram if it
stays down long enough to matter.
