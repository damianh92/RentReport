# Changelog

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
