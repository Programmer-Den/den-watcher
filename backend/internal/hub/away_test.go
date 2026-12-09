package hub

import (
	"context"
	"encoding/hex"
	"errors"
	"testing"
	"time"
)

func TestAPhonePushesFromAwayOnlyWithItsKey(t *testing.T) {
	ctx := context.Background()
	h := openTestHub(t, openTestStore(t), nil)
	if _, err := h.AddPhone(ctx, "Pixel", "7KQM-X2RP"); err != nil {
		t.Fatalf("AddPhone() error = %v", err)
	}
	key := hex.EncodeToString(phoneKey(h.phoneSecret, "7KQMX2RP"))
	push := Push{Now: time.Now().Unix(), NeedKey: true}

	for name, wrong := range map[string]string{
		"no key":          "",
		"not hex":         "zz",
		"another phone's": hex.EncodeToString(phoneKey(h.phoneSecret, "AAAABBBB")),
		"cut short":       key[:62],
	} {
		if h.AwayKey("7KQM-X2RP", wrong) {
			t.Errorf("AwayKey() with %s key = true", name)
		}
		if _, err := h.ReceiveAway(ctx, "7KQM-X2RP", wrong, push); !errors.Is(err, ErrUnknownPhone) {
			t.Errorf("ReceiveAway() with %s key error = %v, want ErrUnknownPhone", name, err)
		}
	}
	answer, err := h.ReceiveAway(ctx, "7kqm-x2rp", key, push)
	if err != nil {
		t.Fatalf("ReceiveAway() with the key error = %v", err)
	}
	if answer.Key != "" {
		t.Error("ReceiveAway() gave the phone's key, which is given only at home")
	}
}

func TestAPushAnswerTellsTheAwayPortWithAProof(t *testing.T) {
	ctx := context.Background()
	h := openTestHub(t, openTestStore(t), nil)
	if _, err := h.AddPhone(ctx, "Pixel", "7KQM-X2RP"); err != nil {
		t.Fatalf("AddPhone() error = %v", err)
	}
	push := Push{Now: time.Now().Unix()}
	key := phoneKey(h.phoneSecret, "7KQMX2RP")
	if answer, err := h.Receive(ctx, "7KQM-X2RP", push); err != nil || answer.Away != "" || answer.AwayProof != awayProof(key, Away{}) {
		t.Errorf("Receive() without an away port = %+v, %v; want no away address, with the proof of none", answer, err)
	}

	away := Away{Address: "home.example.org:9444", Pin: "pin="}
	h.SetAway(away)
	answer, err := h.Receive(ctx, "7KQM-X2RP", push)
	if err != nil || answer.Away != away.Address || answer.AwayPin != away.Pin || answer.AwayProof != awayProof(key, away) {
		t.Errorf("Receive() = %+v, %v; want the away port with its proof", answer, err)
	}
	if answer.AwayProof == awayProof(phoneKey(h.phoneSecret, "AAAABBBB"), away) {
		t.Error("the proof is the same with another phone's key")
	}
	if answer.AwayProof == awayProof(key, Away{Address: away.Address, Pin: "other="}) {
		t.Error("the proof is the same for another pin")
	}
}

func TestTheAwayProofIsTheOneTheAppChecks(t *testing.T) {
	// The same as in the app's ReleaseTest.
	key := make([]byte, 32)
	key[31] = 1
	got := awayProof(key, Away{Address: "home.example.org:9444", Pin: "pin="})
	if want := "1f55ff2b4564520f89c1ce7404371ed99c664b782ed58e3b7dca32d3a47a5532"; got != want {
		t.Errorf("awayProof() = %s, want %s", got, want)
	}
	if got, want := awayProof(key, Away{}), "e16838218173d46e27e9486140b0a928cebc19ab3f9a0e8b90de3b4e70836ddb"; got != want {
		t.Errorf("awayProof() of none = %s, want %s", got, want)
	}
}

func TestOnlyAPhoneOrPCTheHubHasMayAskHowDevicesAreFromAway(t *testing.T) {
	ctx := context.Background()
	h := openTestHub(t, openTestStore(t), nil)
	phone, err := h.AddPhone(ctx, "Pixel", "AAAA-BBBB")
	if err != nil {
		t.Fatalf("AddPhone() error = %v", err)
	}
	address, _ := startAwayDevice(t)
	if _, err := h.Add(ctx, "Laptop", address, KindPC, "7KQM-X2RP"); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	phoneKeyHex := hex.EncodeToString(phoneKey(h.phoneSecret, "AAAABBBB"))
	deviceKeyHex := hex.EncodeToString(deviceKey(h.phoneSecret, "7KQMX2RP"))

	if !h.AwayMember("aaaa-bbbb", phoneKeyHex, "") || !h.AwayMember("7KQM-X2RP", "", deviceKeyHex) {
		t.Error("AwayMember() = false for the phone or the PC with its key")
	}
	if h.AwayMember("AAAA-BBBB", "", "") || h.AwayMember("AAAA-BBBB", phoneKeyHex[:62], "") ||
		h.AwayMember("7KQM-X2RP", deviceKeyHex, "") || h.AwayMember("AAAA-BBBB", "", hex.EncodeToString(deviceKey(h.phoneSecret, "AAAABBBB"))) {
		t.Error("AwayMember() = true without the right key")
	}
	if err := h.Remove(ctx, phone.ID, false); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if h.AwayMember("AAAA-BBBB", phoneKeyHex, "") {
		t.Error("AwayMember() = true for a removed phone, whose key still matches its code")
	}
}
