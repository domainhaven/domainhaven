package ionos

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Die Beispiele der Spezifikation schicken Wahrheitswerte teils als String
// ("isAutorenewSwitchable": "true"). Deshalb werden Werte tolerant gelesen;
// ein unlesbarer Wert bleibt unbekannt, statt die ganze Antwort scheitern
// zu lassen.

// flexBool ist ein optionaler Wahrheitswert aus true/false oder "true"/"false".
type flexBool struct {
	set   bool
	value bool
}

func (b *flexBool) UnmarshalJSON(data []byte) error {
	*b = flexBool{}
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return nil
	}
	switch t := v.(type) {
	case bool:
		*b = flexBool{set: true, value: t}
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "true":
			*b = flexBool{set: true, value: true}
		case "false":
			*b = flexBool{set: true, value: false}
		}
	}
	return nil
}

// ptr liefert nil, wenn der Wert fehlte oder unlesbar war.
func (b flexBool) ptr() *bool {
	if !b.set {
		return nil
	}
	v := b.value
	return &v
}

// flexString ist ein String; andere JSON-Typen ergeben einen leeren String.
type flexString string

func (s *flexString) UnmarshalJSON(data []byte) error {
	*s = ""
	if !bytes.HasPrefix(bytes.TrimSpace(data), []byte(`"`)) {
		return nil
	}
	var v string
	if err := json.Unmarshal(data, &v); err != nil {
		return nil
	}
	*s = flexString(v)
	return nil
}
