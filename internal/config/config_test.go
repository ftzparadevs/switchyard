package config

import (
	"testing"
)

func TestValidation(t *testing.T) {
	cases := map[string]string{
		"unknown field":   "providers: []\nkeyz: []",
		"no keys":         "providers: [{name: a, type: mock}]",
		"short key":       "keys: [{name: k, key: short}]",
		"bad target":      "providers: [{name: a, type: mock}]\nroutes: {x: [{target: b/m}]}\nkeys: [{name: k, key: 0123456789abcdef}]",
		"missing baseurl": "providers: [{name: a, type: openai}]\nkeys: [{name: k, key: 0123456789abcdef}]",
	}
	for name, raw := range cases {
		if _, err := Parse([]byte(raw)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	c, err := Parse([]byte("providers: [{name: a, type: mock}]\nroutes: {x: [{target: a/m}]}\nkeys: [{name: k, key: 0123456789abcdef}]"))
	if err != nil || c.Listen != ":8080" || c.Retry.MaxAttempts != 2 {
		t.Fatalf("defaults not applied: %+v %v", c, err)
	}
}
