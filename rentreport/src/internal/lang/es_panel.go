package lang

// spanishPanel holds the Ingress panel in Spanish.
var spanishPanel = map[string]string{
	"panel.lang":   "es",
	"panel.title":  "RentReport",
	"panel.uptime": "activo hace %s",
	"panel.lede":   "Recibí comprobantes de alquiler por Telegram, archivalos en Google Drive y enviálos por WhatsApp.",
	"panel.footer": "La pestaña Documentation tiene la lista de entidades y una tarjeta lista para el dashboard.",

	"panel.ready":     "<strong>Configuración completa.</strong> Un comprobante que confirmes en Telegram se archiva en Google Drive y se envía por WhatsApp.",
	"panel.not_ready": "<strong>Falta configurar cosas.</strong> Completá las opciones que faltan en la pestaña Configuration del add-on y reincialo.",

	"panel.section.setup":    "Configuración",
	"panel.section.telegram": "Telegram",
	"panel.section.google":   "Google Drive",
	"panel.section.whatsapp": "WhatsApp",
	"panel.section.hass":     "Home Assistant",
	"panel.section.period":   "Período actual",
	"panel.section.receipts": "Comprobantes archivados",

	"panel.telegram.pending": "%d confirmación(es) esperando respuesta",

	"panel.google.not_configured": "Sin configurar",
	"panel.google.setup_hint": "Creá un cliente OAuth de tipo <strong>Desktop app</strong> con el permiso <code>drive.file</code>, " +
		"después poné su ID y su secreto en <code>google_client_id</code> y <code>google_client_secret</code> " +
		"en la pestaña Configuration y reiniciá el add-on. La pestaña Documentation tiene el paso a paso.",
	"panel.google.connected":       "Conectado",
	"panel.google.connected_since": "Conectado desde %s",
	"panel.google.stored_in":       "Los comprobantes se guardan en <code>%s</code>",
	"panel.google.test":            "Probar la conexión",
	"panel.google.forget":          "Olvidar la autorización",
	"panel.google.another":         "Conectar otra cuenta de Google",
	"panel.google.not_authorized":  "Todavía sin autorizar",
	"panel.google.own_files_only":  "El add-on solo ve los archivos que crea él mismo.",
	"panel.google.step_consent": `<a class="authorize" href="%s" target="_blank" rel="noopener">Abrí la pantalla de consentimiento de Google</a> ` +
		"y elegí la cuenta dueña del Drive.",
	"panel.google.step_approve": "Aprobá el acceso. Después el navegador no va a poder abrir una dirección en <code>127.0.0.1</code> " +
		"&mdash; es lo esperado, no hay nada escuchando ahí.",
	"panel.google.step_paste": "Copiá la dirección entera de la barra del navegador y pegala acá abajo.",
	"panel.google.connect":    "Conectar",
	"panel.google.no_link":    "No se pudo armar el enlace de autorización. Revisá la configuración del cliente OAuth.",

	"panel.whatsapp.not_running": "La sesión de WhatsApp no está funcionando.",
	"panel.whatsapp.linked_hint": "Los comprobantes salen desde tu propio número, igual que WhatsApp Web.",
	"panel.whatsapp.link_hint":   "Vinculá tu teléfono para poder enviar comprobantes.",
	"panel.whatsapp.qr_alt":      "Código QR de vinculación de WhatsApp",
	"panel.whatsapp.qr_hint": "En tu teléfono: WhatsApp &rarr; Configuración &rarr; Dispositivos vinculados &rarr; Vincular un dispositivo.<br>" +
		"El código cambia cada pocos segundos; esta página se recarga sola.",
	"panel.whatsapp.unlink":    "Desvincular este dispositivo",
	"panel.whatsapp.show_code": "Mostrar un código de vinculación",

	"panel.hass.not_running":  "Las entidades de Home Assistant no están funcionando.",
	"panel.hass.disabled":     "Las entidades están apagadas. Poné <code>mqtt_enabled</code> en true en la pestaña Configuration para publicarlas.",
	"panel.hass.published":    "%d entidades publicadas por MQTT discovery.",
	"panel.hass.published_at": "%d entidades publicadas por MQTT discovery, última actualización %s.",
	"panel.hass.waiting":      "Los comprobantes no se ven afectados: solo las entidades están esperando.",

	"panel.period.local_time":    "Hora local",
	"panel.period.period":        "Período",
	"panel.period.rollover":      "Día de cambio de mes",
	"panel.period.rollover_hint": "&mdash; desde este día, un comprobante cuenta para el mes siguiente",
	"panel.period.folder":        "Carpeta de Drive",
	"panel.period.filename":      "Nombre de archivo",
	"panel.period.caption":       "Texto de WhatsApp",
	"panel.period.recipient":     "Destinatario",
	"panel.period.not_set":       "sin configurar",

	"panel.table.period":    "Período",
	"panel.table.file":      "Archivo",
	"panel.table.archived":  "Archivado",
	"panel.table.delivered": "Enviado",
	"panel.table.status":    "Estado",
	"panel.receipts.empty":  "Todavía no hay nada archivado. Mandá un comprobante al grupo de Telegram para empezar.",

	"panel.receipt.archived":  "archivado",
	"panel.receipt.delivered": "enviado",
	"panel.receipt.failed":    "falló",

	"panel.notice.open_drive":  "Abrir la carpeta en Drive",
	"panel.notice.form_failed": "No se pudo leer el formulario.",
	"panel.notice.scan":        "Escaneá el código QR de abajo con WhatsApp en tu teléfono: Configuración, Dispositivos vinculados, Vincular un dispositivo.",
	"panel.notice.unlinked":    "El teléfono se desvinculó. Escaneá el código QR nuevo para vincular otro.",
	"panel.notice.connected":   "Google Drive está conectado. Desde ahora se archivan los comprobantes que confirmes en Telegram.",
	"panel.notice.forgotten": "Se borró la autorización guardada. Los archivos que ya están en Drive quedan intactos; " +
		"para revocarle el acceso también hay que quitar la app desde la página de tu cuenta de Google.",
	"panel.notice.drive_ok": "Drive responde y %s/%d está listo.",
}
