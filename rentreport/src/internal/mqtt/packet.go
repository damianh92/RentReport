package mqtt

import (
	"bufio"
	"errors"
	"fmt"
	"io"
)

// Control packet types, carried in the high nibble of the first byte.
const (
	pktConnect    byte = 1
	pktConnack    byte = 2
	pktPublish    byte = 3
	pktSubscribe  byte = 8
	pktSuback     byte = 9
	pktPingreq    byte = 12
	pktPingresp   byte = 13
	pktDisconnect byte = 14
)

// protocolLevel 4 is MQTT 3.1.1, which every broker Home Assistant ships or
// talks to supports.
const protocolLevel byte = 4

// CONNECT flag bits.
const (
	flagCleanSession byte = 0x02
	flagWill         byte = 0x04
	flagWillRetain   byte = 0x20
	flagPassword     byte = 0x40
	flagUsername     byte = 0x80
)

// maxPacketSize bounds an incoming packet. The add-on only ever receives the
// Home Assistant birth message, so anything large is a broker gone wrong.
const maxPacketSize = 1 << 20

// Message is a single publication.
type Message struct {
	Topic   string
	Payload []byte
	// Retain asks the broker to keep the message for future subscribers,
	// which is what makes the entities survive a Home Assistant restart.
	Retain bool
}

// connectOptions are the fields of a CONNECT packet the add-on uses.
type connectOptions struct {
	ClientID  string
	Username  string
	Password  string
	KeepAlive uint16
	// Will is published by the broker if the connection drops without a
	// DISCONNECT, which is how the entities go unavailable when the add-on
	// crashes or the Pi loses power.
	Will *Message
}

func encodeConnect(o connectOptions) ([]byte, error) {
	if o.ClientID == "" {
		return nil, errors.New("a client ID is required")
	}

	flags := flagCleanSession
	if o.Will != nil {
		flags |= flagWill
		if o.Will.Retain {
			flags |= flagWillRetain
		}
	}
	if o.Username != "" {
		flags |= flagUsername
		if o.Password != "" {
			flags |= flagPassword
		}
	}

	body := appendString(nil, "MQTT")
	body = append(body, protocolLevel, flags)
	body = appendUint16(body, o.KeepAlive)

	body = appendString(body, o.ClientID)
	if o.Will != nil {
		body = appendString(body, o.Will.Topic)
		body = appendBytes(body, o.Will.Payload)
	}
	if flags&flagUsername != 0 {
		body = appendString(body, o.Username)
	}
	if flags&flagPassword != 0 {
		body = appendString(body, o.Password)
	}

	return encode(pktConnect<<4, body), nil
}

// encodePublish builds a QoS 0 PUBLISH. QoS 0 is enough: retained state and
// discovery are republished on every reconnect anyway, and TCP already keeps
// the broker from missing a message on a healthy connection.
func encodePublish(m Message) []byte {
	header := pktPublish << 4
	if m.Retain {
		header |= 0x01
	}

	body := appendString(nil, m.Topic)
	body = append(body, m.Payload...)
	return encode(header, body)
}

// encodeSubscribe builds a QoS 0 SUBSCRIBE for one or more topic filters.
func encodeSubscribe(packetID uint16, filters []string) []byte {
	body := appendUint16(nil, packetID)
	for _, filter := range filters {
		body = appendString(body, filter)
		body = append(body, 0) // requested QoS
	}
	// Bit 1 of the header is reserved and must be set on SUBSCRIBE.
	return encode(pktSubscribe<<4|0x02, body)
}

func encodePingreq() []byte    { return encode(pktPingreq<<4, nil) }
func encodeDisconnect() []byte { return encode(pktDisconnect<<4, nil) }

// checkConnack reads the broker's answer to CONNECT.
func checkConnack(header byte, body []byte) error {
	if header>>4 != pktConnack {
		return fmt.Errorf("expected a CONNACK, got packet type %d", header>>4)
	}
	if len(body) < 2 {
		return errors.New("truncated CONNACK")
	}
	if code := body[1]; code != 0 {
		return fmt.Errorf("the broker refused the connection: %s", connackReason(code))
	}
	return nil
}

func connackReason(code byte) string {
	switch code {
	case 1:
		return "unacceptable protocol version"
	case 2:
		return "client identifier rejected"
	case 3:
		return "server unavailable"
	case 4:
		return "bad user name or password"
	case 5:
		return "not authorized"
	default:
		return fmt.Sprintf("code %d", code)
	}
}

// decodePublish reads an inbound publication. Only QoS 0 is subscribed to, but
// a broker that downgrades badly is tolerated rather than fatal.
func decodePublish(header byte, body []byte) (Message, error) {
	topic, rest, err := readString(body)
	if err != nil {
		return Message{}, fmt.Errorf("reading the topic: %w", err)
	}

	if qos := (header >> 1) & 0x03; qos > 0 {
		if len(rest) < 2 {
			return Message{}, errors.New("truncated packet identifier")
		}
		rest = rest[2:]
	}

	return Message{Topic: topic, Payload: rest, Retain: header&0x01 != 0}, nil
}

// readPacket reads one control packet off the wire.
func readPacket(r *bufio.Reader) (byte, []byte, error) {
	header, err := r.ReadByte()
	if err != nil {
		return 0, nil, err
	}

	length, err := readLength(r)
	if err != nil {
		return 0, nil, err
	}
	if length > maxPacketSize {
		return 0, nil, fmt.Errorf("the broker sent a packet of %d bytes", length)
	}

	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return 0, nil, err
	}
	return header, body, nil
}

// encode prepends the fixed header to a packet body.
func encode(header byte, body []byte) []byte {
	packet := make([]byte, 0, len(body)+5)
	packet = append(packet, header)
	packet = appendLength(packet, len(body))
	return append(packet, body...)
}

// appendLength writes the variable byte integer MQTT uses for lengths.
func appendLength(b []byte, n int) []byte {
	for {
		digit := byte(n % 128)
		n /= 128
		if n > 0 {
			digit |= 0x80
		}
		b = append(b, digit)
		if n == 0 {
			return b
		}
	}
}

func readLength(r *bufio.Reader) (int, error) {
	value, multiplier := 0, 1
	for range 4 {
		digit, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		value += int(digit&0x7f) * multiplier
		if digit&0x80 == 0 {
			return value, nil
		}
		multiplier *= 128
	}
	return 0, errors.New("malformed remaining length")
}

func appendUint16(b []byte, v uint16) []byte {
	return append(b, byte(v>>8), byte(v))
}

func appendBytes(b, value []byte) []byte {
	b = appendUint16(b, uint16(len(value)))
	return append(b, value...)
}

func appendString(b []byte, s string) []byte {
	b = appendUint16(b, uint16(len(s)))
	return append(b, s...)
}

// readString reads a length prefixed string and returns what follows it.
func readString(b []byte) (string, []byte, error) {
	if len(b) < 2 {
		return "", nil, errors.New("truncated length prefix")
	}
	length := int(b[0])<<8 | int(b[1])
	if len(b) < 2+length {
		return "", nil, errors.New("truncated string")
	}
	return string(b[2 : 2+length]), b[2+length:], nil
}
