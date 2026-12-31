package outbound

import (
	"crypto/md5"
	"encoding/hex"
	"testing"

	transport "github.com/metacubex/mihomo/transport/trojan"
)

func TestFastupTrojanPasswordDerivationWithExplicitMpw(t *testing.T) {
	const password = "synthetic-password"
	const mpw = "rotated-mpw"

	derived, fastup := deriveTrojanPassword(password, mpw)
	if !fastup {
		t.Fatal("explicit mpw was not detected as Fastup")
	}
	digest := md5.Sum([]byte(password + mpw))
	if derived != hex.EncodeToString(digest[:]) {
		t.Fatalf("got %q, want %q", derived, hex.EncodeToString(digest[:]))
	}
	if transport.Key(derived) == transport.Key(password) {
		t.Fatal("Fastup key did not change")
	}
}

func TestFastupTrojanPasswordDerivationWithSuffix(t *testing.T) {
	const password = "synthetic-password#fastup"

	derived, fastup := deriveTrojanPassword(password, "")
	if !fastup {
		t.Fatal("Fastup suffix was not detected")
	}
	digest := md5.Sum([]byte("synthetic-password" + defaultFastupMpw))
	if derived != hex.EncodeToString(digest[:]) {
		t.Fatalf("got %q, want %q", derived, hex.EncodeToString(digest[:]))
	}
}

func TestStandardTrojanUnchanged(t *testing.T) {
	const password = "ordinary-password"
	derived, fastup := deriveTrojanPassword(password, "")
	if fastup || derived != password {
		t.Fatal("standard Trojan behavior changed")
	}
}
