package sprites

import (
	"regexp"
	"testing"
)

func TestName(t *testing.T) {
	a, b := Name("ave-dev", "chat_2KdpJLjUvjsmJu62mAd64EvPWRK"), Name("ave-dev", "chat_2KdpJLjUvjsmJu62mAd64EvPWRL")
	if a != Name("ave-dev", "chat_2KdpJLjUvjsmJu62mAd64EvPWRK") {
		t.Fatal("names must be stable")
	}
	if a == b {
		t.Fatal("different chats must get different Sprites")
	}
	if !regexp.MustCompile(`^ave-dev-[a-z0-9]{16}$`).MatchString(a) {
		t.Fatalf("invalid Sprite name %q", a)
	}
}
