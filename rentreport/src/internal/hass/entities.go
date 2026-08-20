package hass

import (
	"encoding/json"
	"fmt"

	"rentreport/internal/lang"
)

const (
	// discoveryPrefix is where Home Assistant listens for entity definitions.
	discoveryPrefix = "homeassistant"
	// nodeID groups the add-on entities under one path.
	nodeID = "rentreport"

	// stateTopic carries every entity in a single retained JSON document, so
	// one publication updates the whole device instead of a dozen.
	stateTopic = "rentreport/state"
	// availabilityTopic is what marks the entities unavailable when the
	// add-on is stopped or has crashed.
	availabilityTopic = "rentreport/availability"
	// birthTopic is where Home Assistant announces it has (re)started, which
	// is when the discovery payloads are published again.
	birthTopic = "homeassistant/status"

	payloadOnline  = "online"
	payloadOffline = "offline"

	// payloadNone is what Home Assistant reads as "unknown".
	payloadNone = "None"
)

// entity is one Home Assistant entity. Every entity reads its state and its
// attributes out of the same document: "<key>" holds the state and
// "<key>_attributes" the attribute object.
type entity struct {
	component string
	key       string
	objectID  string
	// nameKey names the message holding the displayed name. The entity ID is
	// built from objectID instead, so it stays the same in every language and
	// an automation survives a change of the locale option.
	nameKey string
	extra   map[string]any
}

// entities is the full set the add-on publishes.
var entities = []entity{
	{
		component: "sensor",
		key:       "status",
		objectID:  "rentreport_status",
		nameKey:   "entity.status",
		extra:     map[string]any{"icon": "mdi:receipt-text-check"},
	},
	{
		component: "sensor",
		key:       "period",
		objectID:  "rentreport_current_period",
		nameKey:   "entity.period",
		extra:     map[string]any{"icon": "mdi:calendar-month"},
	},
	{
		component: "sensor",
		key:       "last_delivery",
		objectID:  "rentreport_last_delivery",
		nameKey:   "entity.last_delivery",
		extra:     map[string]any{"device_class": "timestamp"},
	},
	{
		component: "sensor",
		key:       "receipts",
		objectID:  "rentreport_receipts",
		nameKey:   "entity.receipts",
		extra: map[string]any{
			"icon": "mdi:file-document-multiple",
		},
	},
	{
		component: "binary_sensor",
		key:       "whatsapp",
		objectID:  "rentreport_whatsapp",
		nameKey:   "entity.whatsapp",
		extra: map[string]any{
			"device_class": "connectivity",
			"payload_on":   "ON",
			"payload_off":  "OFF",
		},
	},
	{
		component: "binary_sensor",
		key:       "drive",
		objectID:  "rentreport_google_drive",
		nameKey:   "entity.drive",
		extra: map[string]any{
			"device_class": "connectivity",
			"payload_on":   "ON",
			"payload_off":  "OFF",
		},
	},
}

// discoveryTopic is where Home Assistant expects the entity definition.
func (e entity) discoveryTopic() string {
	return fmt.Sprintf("%s/%s/%s/%s/config", discoveryPrefix, e.component, nodeID, e.key)
}

// config renders the discovery payload.
func (e entity) config(t *lang.Catalog, version string) map[string]any {
	config := map[string]any{
		"name":      t.T(e.nameKey),
		"unique_id": e.objectID,
		// object_id is what the entity ID is built from, so the entities are
		// named the same on every installation.
		"object_id":                e.objectID,
		"state_topic":              stateTopic,
		"value_template":           fmt.Sprintf("{{ value_json.%s }}", e.key),
		"json_attributes_topic":    stateTopic,
		"json_attributes_template": fmt.Sprintf("{{ value_json.%s_attributes | tojson }}", e.key),
		"availability_topic":       availabilityTopic,
		"payload_available":        payloadOnline,
		"payload_not_available":    payloadOffline,
		"device":                   deviceInfo(t, version),
		"origin": map[string]any{
			"name":       "RentReport",
			"sw_version": version,
		},
	}
	for name, value := range e.extra {
		config[name] = value
	}
	if e.key == "receipts" {
		config["unit_of_measurement"] = t.T("entity.unit")
	}
	return config
}

// deviceInfo groups every entity under one device in Home Assistant.
func deviceInfo(t *lang.Catalog, version string) map[string]any {
	return map[string]any{
		"identifiers":  []string{nodeID},
		"name":         "RentReport",
		"manufacturer": "RentReport",
		"model":        t.T("entity.model"),
		"sw_version":   version,
	}
}

// discoveryMessages renders every entity definition.
func discoveryMessages(t *lang.Catalog, version string) ([]discovery, error) {
	messages := make([]discovery, 0, len(entities))
	for _, e := range entities {
		payload, err := json.Marshal(e.config(t, version))
		if err != nil {
			return nil, fmt.Errorf("encoding the %s discovery payload: %w", e.objectID, err)
		}
		messages = append(messages, discovery{Topic: e.discoveryTopic(), Payload: payload})
	}
	return messages, nil
}

type discovery struct {
	Topic   string
	Payload []byte
}
