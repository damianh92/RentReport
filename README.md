# RentReport

Home Assistant add-on repository for **RentReport**: send a rent receipt to a
private Telegram group, and it gets archived in Google Drive under a
date-based name and forwarded over WhatsApp from your personal number.

Built for a Raspberry Pi 5 running Home Assistant OS. A single static Go
binary, no headless browser and no Node runtime, so it idles at around 35 MB
of RAM.

## Installation

1. In Home Assistant, go to **Settings → Add-ons → Add-on store**.
2. Open the three-dot menu → **Repositories**, and add the URL of this
   repository.
3. Install **RentReport** from the store. The Supervisor builds it on the Pi;
   the first build takes a couple of minutes.
4. Follow the setup guide in the add-on **Documentation** tab.

## How it works

```
private Telegram group
        |  photo / image file / PDF  +  commands
        v
+-------------------------------------------+
|  rentreport add-on (aarch64)              |
|                                           |
|  telegram   long polling, privacy off     |
|  period     day >= 28 -> next month       |
|  drive      REST v3, drive.file scope     |
|  whatsapp   whatsmeow companion device    |
|  mqtt       discovery -> HA entities      |
|  web        ingress panel: QR, setup      |
|                                           |
|  /data  tokens, WhatsApp session, history |
+-------------------------------------------+
```

A receipt is never forwarded without an explicit confirmation in Telegram, and
WhatsApp delivery only runs after the Drive upload succeeded.

Six entities are published over MQTT discovery — status, current period, last
delivery, receipt count, WhatsApp and Drive — so the rent can be shown on a
dashboard and drive automations. They are a convenience: the pipeline works
with no broker at all.

Everything a person reads is available in English and Spanish, chosen with the
`locale` option: the bot, the panel, the setup checklist and the entity names.
The Telegram commands are translated too (`/estado`, `/reenviar`, …), and both
languages are always accepted so changing the option breaks nothing. Entity IDs
and state values stay English, since automations key off them, and so does the
log.

## Development

The add-on is a plain Go module under `rentreport/src`:

```sh
cd rentreport/src
go test ./...
go build ./cmd/rentreport
```

To run it outside Home Assistant, point it at a hand-written options file:

```sh
RENTREPORT_OPTIONS=./options.json \
RENTREPORT_ADDR=127.0.0.1:8099 \
RENTREPORT_DATA=./devdata \
  ./rentreport
```

Telegram uses long polling, so a real bot token works from a laptop with no
open ports and no public URL. Point `telegram_chat_id` at a throwaway group to
try the flow before installing anything on the Pi.

## Roadmap

- [x] Add-on skeleton, options loading and validation, Ingress status panel
- [x] Telegram intake: photos, image files, PDFs, commands, confirmation flow
- [x] Google Drive: OAuth authorization, folder tree, uploads
- [x] WhatsApp: device linking via QR, image and document delivery
- [x] MQTT entities published to Home Assistant with discovery
- [x] English and Spanish throughout, including the Telegram commands
- [x] Watchdog and Telegram warning for a WhatsApp session that stays down
