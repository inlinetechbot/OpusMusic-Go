package calls

import (
	"encoding/base64"
	"fmt"

	tg "github.com/xAmarnath/gogram/telegram"
)

// DecodePyrogramSession converts a Pyrogram v2 base64 session string into a gogram Session.
func DecodePyrogramSession(encoded string) (*tg.Session, error) {
	const (
		dcIDSize     = 1
		apiIDSize    = 4
		testModeSize = 1
		authKeySize  = 256
		userIDSize   = 8
		isBotSize    = 1
	)

	for len(encoded)%4 != 0 {
		encoded += "="
	}

	raw, err := base64.URLEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("base64 decode session: %w", err)
	}

	expected := dcIDSize + apiIDSize + testModeSize + authKeySize + userIDSize + isBotSize
	if len(raw) != expected {
		return nil, fmt.Errorf("unexpected pyrogram session length %d (expected %d)", len(raw), expected)
	}

	appID := int32(uint32(raw[1])<<24 | uint32(raw[2])<<16 | uint32(raw[3])<<8 | uint32(raw[4]))
	if appID <= 0 {
		return nil, fmt.Errorf("invalid app id %d in session", appID)
	}

	return &tg.Session{
		Hostname: tg.ResolveDC(int(raw[0]), raw[5] != 0, false),
		AppID:    appID,
		Key:      raw[6 : 6+authKeySize],
	}, nil
}
