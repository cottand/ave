package id

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestRoundTrip(t *testing.T) {
	s := New("user_message")
	if !strings.HasPrefix(s, "user_message_") {
		t.Fatalf("unexpected prefix: %s", s)
	}

	name, u, err := Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	if name != "user_message" {
		t.Fatalf("name = %q", name)
	}
	if u.Version() != 7 {
		t.Fatalf("version = %d", u.Version())
	}
	if New("x") == New("x") {
		t.Fatal("ids are not unique")
	}
}

func TestLeadingZeros(t *testing.T) {
	var u uuid.UUID
	u[15] = 1
	s := "z_" + encode(u)

	_, got, err := Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	if got != u {
		t.Fatalf("got %s, want %s", got, u)
	}
}

func TestChecksum(t *testing.T) {
	s := New("chat")
	last := s[len(s)-1]
	swap := byte('2')
	if last == swap {
		swap = '3'
	}
	tampered := s[:len(s)-1] + string(swap)

	if _, _, err := Parse(tampered); !errors.Is(err, ErrChecksum) && !errors.Is(err, ErrFormat) {
		t.Fatalf("expected checksum error, got %v", err)
	}
}

func TestMalformed(t *testing.T) {
	for _, s := range []string{"", "chat", "chat_", "_abc", "chat_0OIl"} {
		if _, _, err := Parse(s); err == nil {
			t.Errorf("Parse(%q) succeeded", s)
		}
	}
}

func TestValidate(t *testing.T) {
	if err := Validate("bot", New("bot")); err != nil {
		t.Fatal(err)
	}
	if err := Validate("bot", New("user")); err == nil {
		t.Fatal("expected name mismatch")
	}
}
