package secretbox

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func key(fill byte) string {
	return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{fill}, keyBytes))
}

func parse(t *testing.T, setting string) *Box {
	t.Helper()
	box, err := Parse(setting)
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func TestSealedValueOpensOnlyInItsPlace(t *testing.T) {
	box := parse(t, key(1))
	sealed, err := box.Seal("user 1", "JBSWY3DP")
	if err != nil {
		t.Fatal(err)
	}
	if !Sealed(sealed) || strings.Contains(sealed, "JBSWY3DP") {
		t.Fatalf("not sealed: %q", sealed)
	}
	if plain, current, err := box.Open("user 1", sealed); err != nil || plain != "JBSWY3DP" || !current {
		t.Errorf("Open = %q, %v, %v", plain, current, err)
	}
	if _, _, err := box.Open("user 2", sealed); !errors.Is(err, ErrWrongKey) {
		t.Errorf("a value moved to another row opened: %v", err)
	}
	if again, _ := box.Seal("user 1", "JBSWY3DP"); again == sealed {
		t.Error("the same value sealed twice reads the same")
	}
}

func TestKeyIsReplacedByPuttingTheNewOneInFront(t *testing.T) {
	sealed, _ := parse(t, key(1)).Seal("p", "token")

	plain, current, err := parse(t, key(2)+", "+key(1)).Open("p", sealed)
	if err != nil || plain != "token" || current {
		t.Errorf("Open = %q, %v, %v; want the value, marked to be written again", plain, current, err)
	}
	if _, _, err := parse(t, key(2)).Open("p", sealed); !errors.Is(err, ErrWrongKey) {
		t.Errorf("err = %v, want ErrWrongKey", err)
	}
	if _, _, err := parse(t, "").Open("p", sealed); !errors.Is(err, ErrNoKey) {
		t.Errorf("err = %v, want ErrNoKey", err)
	}
}

func TestWithoutAKeyValuesAreStoredAsTheyAre(t *testing.T) {
	var none *Box
	if stored, err := none.Seal("p", "token"); err != nil || stored != "token" {
		t.Errorf("Seal = %q, %v", stored, err)
	}
	if plain, current, err := none.Open("p", "token"); err != nil || plain != "token" || !current {
		t.Errorf("Open = %q, %v, %v", plain, current, err)
	}
	// Written before the key was set: still read, and due to be sealed.
	if plain, current, err := parse(t, key(1)).Open("p", "token"); err != nil || plain != "token" || current {
		t.Errorf("Open = %q, %v, %v", plain, current, err)
	}
}

func TestBadKeyIsRefusedWithoutBeingRepeated(t *testing.T) {
	for _, bad := range []string{"not base64!", base64.StdEncoding.EncodeToString([]byte("short")), key(1) + ","} {
		_, err := Parse(bad)
		if err == nil {
			t.Errorf("%q was accepted", bad)
			continue
		}
		if strings.Contains(err.Error(), strings.TrimSuffix(bad, ",")) {
			t.Errorf("the error repeats the key: %v", err)
		}
	}
}

func TestDamagedValueIsAnError(t *testing.T) {
	box := parse(t, key(1))
	for _, stored := range []string{prefix + "%%%", prefix, prefix + "AAAA"} {
		if _, _, err := box.Open("p", stored); err == nil {
			t.Errorf("%q opened", stored)
		}
	}
}
