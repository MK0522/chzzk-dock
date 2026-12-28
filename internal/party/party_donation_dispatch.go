package party

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
)

func partyDonationDispatchPath(operation, channel string, partyNo, settingNo int64) string {
	key := sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d:%d", operation, channel, partyNo, settingNo)))
	return filepath.Join(partyDataDir(), "party-donation-dispatch", fmt.Sprintf("%x.lock", key))
}

func partyDonationDispatched(operation, channel string, partyNo, settingNo int64) bool {
	_, err := os.Stat(partyDonationDispatchPath(operation, channel, partyNo, settingNo))
	return err == nil || !os.IsNotExist(err)
}

// reservePartyDonationDispatch survives restarts. A marker is created only after request preflight;
// an ambiguous send or readback must not automatically free it.
func reservePartyDonationDispatch(operation, channel string, partyNo, settingNo int64) error {
	path := partyDonationDispatchPath(operation, channel, partyNo, settingNo)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	// No channel or participant identifiers are written.
	if _, err := file.WriteString("dispatch reserved\n"); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

func clearConfirmedPartyDonationStart(channel string, partyNo int64) {
	_ = os.Remove(partyDonationDispatchPath("start", channel, partyNo, 0))
}
