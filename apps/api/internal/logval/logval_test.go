package logval

import (
	"reflect"
	"testing"
)

func TestStringRemovesOnlyLineBreaks(t *testing.T) {
	cases := map[string]string{
		"":           "",
		"evt_123":    "evt_123",
		"a\nb":       "ab",
		"a\rb":       "ab",
		"a\r\nb\n\r": "ab",
		"\n":         "",
		"日本語 と 記号!#$%&'()*+,-./:;<=>?@[]^_`{|}~": "日本語 と 記号!#$%&'()*+,-./:;<=>?@[]^_`{|}~",
		"tab\tと 全角　スペース":                         "tab\tと 全角　スペース",
		"POST /v1/admin/coaches/{id}":            "POST /v1/admin/coaches/{id}",
		`{"id":"x\ny"}`:                          `{"id":"x\ny"}`, // JSON のエスケープ（\ と n の2文字）は改行ではないので残す
	}
	for in, want := range cases {
		if got := String(in); got != want {
			t.Errorf("String(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStrings(t *testing.T) {
	if got := Strings(nil); got != nil {
		t.Fatalf("Strings(nil) = %#v, want nil", got)
	}
	if got := Strings([]string{}); got == nil || len(got) != 0 {
		t.Fatalf("Strings(empty) = %#v, want empty non-nil", got)
	}
	in := []string{"a\nb", "c", "画像\r"}
	got := Strings(in)
	if !reflect.DeepEqual(got, []string{"ab", "c", "画像"}) {
		t.Fatalf("Strings = %#v", got)
	}
	if in[0] != "a\nb" {
		t.Fatal("input slice must not be modified")
	}
}
