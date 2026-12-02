package lang

// spanish is the Spanish catalog. Its key set is checked against the English
// one, which is the reference.
var spanish = merge(spanishCore, spanishPanel)

var spanishCore = map[string]string{
	// -----------------------------------------------------------------
	// Telegram commands. Telegram only allows a-z, 0-9 and _ in a command
	// name, so these carry no accents.
	// -----------------------------------------------------------------
	"cmd.status.name": "estado",
	"cmd.status.desc": "Ver la configuración y el estado del pipeline",
	"cmd.last.name":   "ultimo",
	"cmd.last.desc":   "Ver el último comprobante archivado",
	"cmd.period.name": "periodo",
	"cmd.period.desc": "Fijar el período del comprobante pendiente, por ejemplo /periodo 2026-09",
	"cmd.cancel.name": "cancelar",
	"cmd.cancel.desc": "Descartar el comprobante pendiente",
	"cmd.resend.name": "reenviar",
	"cmd.resend.desc": "Volver a enviar el último comprobante archivado",
	"cmd.link.name":   "vincular",
	"cmd.link.desc":   "Vincular o volver a vincular la sesión de WhatsApp",
	"cmd.help.name":   "ayuda",
	"cmd.help.desc":   "Ver qué hace este bot",

	// -----------------------------------------------------------------
	// Telegram replies
	// -----------------------------------------------------------------
	"bot.help": `RentReport archiva tus comprobantes de alquiler y se los envía a tu propietario.

Mandá una foto, un archivo de imagen o un PDF a este grupo y te voy a pedir que
confirmes el período antes de que algo salga del dispositivo. Mandarlo como
archivo en vez de como foto conserva la calidad original.

Comandos:
/estado    configuración y estado del pipeline
/ultimo    último comprobante archivado
/periodo   fijar el período del comprobante pendiente, por ejemplo /periodo 2026-09
/cancelar  descartar el comprobante pendiente
/reenviar  volver a enviar el último comprobante archivado
/vincular  vincular o volver a vincular la sesión de WhatsApp`,

	"bot.unknown_command": "No conozco ese comando. Mandá /ayuda para ver la lista.",
	"bot.chat_id": "Configuración: este chat tiene el ID %d.\n\n" +
		"Ponelo en la opción telegram_chat_id del add-on y reincialo. Hasta entonces ignoro todo.",

	"bot.file.unsupported":  "No puedo archivar este archivo: el formato %s no está soportado.\n\nMandá una foto, un archivo de imagen o un PDF.",
	"bot.file.heic":         "Es un archivo HEIC. Lo voy a archivar tal cual, pero WhatsApp puede no mostrar la vista previa. Mandarlo como foto normal evita eso.",
	"bot.file.unknown_size": "tamaño desconocido",
	"bot.file.more":         "           %s (%s)\n",
	"bot.file.set":          "%s (%d archivos)",

	"bot.store_failed": "No pude guardar este comprobante, así que los botones no sobrevivirían a un reinicio. Mandalo de nuevo.",

	"bot.button.previous":      "◀ Mes anterior",
	"bot.button.next":          "Mes siguiente ▶",
	"bot.button.confirm":       "✅ Confirmar",
	"bot.button.cancel":        "✖ Cancelar",
	"bot.button.edit_caption":  "✏️ Editar texto",
	"bot.button.reset_caption": "↩ Texto original",

	"bot.expired.short": "Esta confirmación ya no está activa.",
	"bot.expired.long":  "Esta confirmación ya no está activa. Mandá el comprobante de nuevo.",

	"bot.working.answer":  "Trabajando",
	"bot.working.prompt":  "Procesando %s …",
	"bot.cancelled.short": "Cancelado",
	"bot.cancelled.reply": "Cancelado.",
	"bot.cancelled.long":  "Cancelado. No se subió ni se envió nada.",
	"bot.cancel.nothing":  "No hay nada para cancelar.",

	"bot.prompt.title":          "Comprobante de alquiler — %s\n\n",
	"bot.prompt.file":           "Archivo:   %s (%s)\n",
	"bot.prompt.drive":          "Drive:     %s/%d\n",
	"bot.prompt.whatsapp":       "WhatsApp:  %s\n",
	"bot.prompt.caption":        "Texto:     %s\n",
	"bot.prompt.caption_edited": "Texto:     %s (editado)\n",
	"bot.prompt.from":           "De:        %s\n",
	"bot.prompt.replaces":       "\n⚠ Ya había un comprobante de %s archivado el %s. Al confirmar se reemplaza.\n",
	"bot.prompt.warning":        "\n⚠ %s\n",
	"bot.prompt.confirm":        "\nConfirmá para archivarlo en Drive y enviarlo por WhatsApp.",

	"bot.caption.ask":         "Respondé a este mensaje con el texto para WhatsApp de este comprobante. Solo cambia este envío. Ahora dice:\n\n%s",
	"bot.caption.placeholder": "Texto para WhatsApp",
	"bot.caption.set":         "Texto cambiado para este envío.",
	"bot.caption.reset":       "Texto original",

	"bot.process.download_failed": "No pude descargar el comprobante desde Telegram:\n%s",
	"bot.process.not_archived":    "Descargué %s (%s), pero no se subió ni se envió nada.\n\n%s",
	"bot.process.upload_failed":   "Falló la subida a Google Drive, así que no se envió nada por WhatsApp:\n%s",
	"bot.process.not_forwarded":   "Archivé %s en Drive.\n%s\n\nNo se envió: %s",
	"bot.process.delivery_failed": "Archivé %s en Drive.\n%s\n\nFalló el envío por WhatsApp: %s\n" +
		"Usá /reenviar para intentar de nuevo sin volver a subirlo.",
	"bot.process.done": "Listo.\n\nArchivé %s en Drive y lo envié a %s a las %s.\n%s",

	"bot.period.usage":       "Usá /periodo AAAA-MM, por ejemplo /periodo 2026-09.",
	"bot.period.usage_error": "%s. Usá /periodo AAAA-MM, por ejemplo /periodo 2026-09.",
	"bot.period.nothing":     "No hay ningún comprobante esperando confirmación. Mandá uno primero.",
	"bot.period.set":         "Período fijado en %s.",

	"bot.resend.usage_error":     "%s. Usá /reenviar AAAA-MM, o /reenviar solo para el último.",
	"bot.resend.none_for_period": "No hay ningún comprobante archivado para %s.",
	"bot.resend.not_in_drive":    "Ese comprobante no está en Drive, así que no hay nada para releer. Mandalo de nuevo.",
	"bot.resend.reading":         "Leyendo %s desde Drive …",
	"bot.resend.read_failed":     "No pude leer el comprobante desde Drive:\n%s",
	"bot.resend.delivery_failed": "Falló el envío por WhatsApp:\n%s",
	"bot.resend.sent":            "Envié %s a %s.",

	"bot.link.already": "WhatsApp ya está vinculado. Desvinculalo primero desde el panel de RentReport si querés usar otro teléfono.",
	"bot.link.failed":  "No pude iniciar la vinculación: %s",
	"bot.link.scan":    "Abrí el panel de RentReport en Home Assistant y escaneá el código QR con WhatsApp en tu teléfono (Configuración, Dispositivos vinculados).",

	"period.invalid":       "período %q inválido, se espera AAAA-MM",
	"period.invalid_year":  "año inválido en el período %q",
	"period.invalid_month": "mes inválido en el período %q",

	"bot.status.title":    "Estado de RentReport\n\n",
	"bot.status.setup":    "Configuración\n",
	"bot.status.pipeline": "\nPipeline\n",
	"bot.status.period":   "\nPeríodo\n",
	"bot.status.now":      "  Ahora:   %s (%s)\n",
	"bot.status.current":  "  Actual:  %s (%s)\n",
	"bot.status.rollover": "  Cambia de mes el día %d\n",
	"bot.status.pending":  "\nConfirmaciones pendientes: %d\n",
	"bot.status.receipts": "Comprobantes archivados: %d",
	"bot.status.drive":    "Google Drive",
	"bot.status.whatsapp": "WhatsApp",

	"bot.last.none":          "Todavía no se archivó ningún comprobante.",
	"bot.last.period":        "Último comprobante: %s (%s)\n",
	"bot.last.file":          "Archivo:   %s (%s)\n",
	"bot.last.archived":      "Archivado: %s\n",
	"bot.last.delivered":     "Enviado:   %s\n",
	"bot.last.not_delivered": "Enviado:   todavía no\n",
	"bot.last.error":         "\nÚltimo error: %s",

	"notify.unlinked": "WhatsApp ya no está vinculado: %s\n\n" +
		"Abrí el panel de RentReport y escaneá el código QR. Hasta entonces no se pueden enviar comprobantes.",
	"notify.attention":    "La sesión de WhatsApp necesita atención: %s\n%s",
	"notify.relinked":     "WhatsApp se vinculó de nuevo. Ya se pueden enviar comprobantes.",
	"notify.offline_long": "WhatsApp lleva %s sin conexión, así que no se pueden reenviar comprobantes. Abrí el panel de RentReport para ver qué pasa: si el teléfono desvinculó el dispositivo, hay que escanear un QR nuevo.",
	"notify.back_online":  "WhatsApp volvió a conectarse. Ya se pueden reenviar comprobantes.",

	// -----------------------------------------------------------------
	// Pipeline stages
	// -----------------------------------------------------------------
	"stage.drive.unwired":        "El archivado en Google Drive no está funcionando.",
	"stage.drive.unavailable":    "Google Drive no está disponible.",
	"stage.drive.not_configured": "Google Drive no está configurado: completá google_client_id y google_client_secret en las opciones del add-on.",
	"stage.drive.not_authorized": "Google Drive todavía no está autorizado. Abrí el panel de RentReport y conectá tu cuenta de Google.",

	"stage.whatsapp.unwired":     "El envío por WhatsApp no está funcionando.",
	"stage.whatsapp.unavailable": "WhatsApp no está disponible.",
	"stage.whatsapp.starting":    "La sesión de WhatsApp todavía se está iniciando.",
	"stage.whatsapp.not_linked":  "WhatsApp todavía no está vinculado. Abrí el panel de RentReport y escaneá el código QR con WhatsApp en tu teléfono.",
	"stage.whatsapp.offline":     "La sesión de WhatsApp está desconectada; se reconecta sola. Probá de nuevo en un momento.",

	// -----------------------------------------------------------------
	// WhatsApp session
	// -----------------------------------------------------------------
	"wa.not_started":        "sin iniciar",
	"wa.opening_store":      "abriendo el almacén de la sesión",
	"wa.link_failed":        "no se pudo iniciar la vinculación",
	"wa.connecting":         "conectando",
	"wa.reconnecting":       "reconectando",
	"wa.unlinked":           "desvinculado",
	"wa.scan_qr":            "escaneá el código QR con WhatsApp en tu teléfono",
	"wa.linked":             "vinculado",
	"wa.qr_expired":         "el código QR expiró, iniciá la vinculación de nuevo",
	"wa.link_not_completed": "la vinculación no se completó, probá de nuevo",
	"wa.connected":          "conectado",
	"wa.offline":            "desconectado, reconectando",
	"wa.phone_unlinked":     "el teléfono desvinculó este dispositivo",
	"wa.replaced":           "otro cliente tomó la sesión",
	"wa.outdated":           "WhatsApp considera que este cliente está desactualizado",
	"wa.banned":             "WhatsApp bloqueó temporalmente este número",

	"wa.err.logged_out": "WhatsApp cerró la sesión: %s",
	"wa.err.replaced":   "Esta sesión se abrió en otro lado. Reiniciá el add-on para recuperarla.",
	"wa.err.outdated":   "Actualizá el add-on: WhatsApp se niega a hablar con esta versión.",

	// -----------------------------------------------------------------
	// Telegram worker
	// -----------------------------------------------------------------
	"tg.not_started": "sin iniciar",
	"tg.disabled":    "desactivado, no hay token del bot configurado",
	"tg.connecting":  "conectando",
	"tg.connected":   "conectado como @%s",
	"tg.stopped":     "detenido",

	// -----------------------------------------------------------------
	// Setup checks
	// -----------------------------------------------------------------
	"check.token.name":  "Token del bot de Telegram",
	"check.token.set":   "Configurado.",
	"check.token.unset": "Sin configurar. Creá un bot con @BotFather y pegá su token.",

	"check.chat.name":  "Chat de Telegram",
	"check.chat.set":   "Escuchando el chat %d.",
	"check.chat.unset": "Sin configurar. Agregá el bot a tu grupo privado; el log informa el ID de chat de cualquier mensaje que reciba.",

	"check.google.name":      "Cliente OAuth de Google",
	"check.google.set":       "Configurado. La autorización se completa desde este panel.",
	"check.google.unset":     "Sin configurar. Creá un cliente OAuth de tipo Desktop app con el permiso drive.file.",
	"check.google.no_id":     "Falta el client ID.",
	"check.google.no_secret": "Falta el client secret.",

	"check.recipient.name":    "Destinatario de WhatsApp",
	"check.recipient.set":     "Los comprobantes se van a enviar a %s.",
	"check.recipient.unset":   "Sin configurar. Usá el formato internacional, por ejemplo +5491122334455.",
	"check.recipient.invalid": "%q no es un número de teléfono internacional válido.",

	"check.timezone.name":   "Zona horaria",
	"check.timezone.ok":     "%s",
	"check.timezone.failed": "No se pudo cargar %q, se usa UTC.",

	// -----------------------------------------------------------------
	// Home Assistant bridge
	// -----------------------------------------------------------------
	"mqtt.not_started":  "sin iniciar",
	"mqtt.disabled":     "desactivado en las opciones del add-on",
	"mqtt.stopped":      "detenido",
	"mqtt.connecting":   "conectando",
	"mqtt.waiting":      "esperando un broker",
	"mqtt.connected":    "conectado",
	"mqtt.reconnecting": "reconectando",

	// -----------------------------------------------------------------
	// Home Assistant entities
	// -----------------------------------------------------------------
	"entity.status":        "Estado",
	"entity.period":        "Período actual",
	"entity.last_delivery": "Último envío",
	"entity.receipts":      "Comprobantes",
	"entity.whatsapp":      "WhatsApp",
	"entity.drive":         "Google Drive",
	"entity.model":         "Pipeline de comprobantes de alquiler",
	"entity.unit":          "comprobantes",
}
