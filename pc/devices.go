package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/windows"
)

type device struct {
	Digest   []byte
	Address  string
	PairedAt int64
	Model    string `json:",omitempty"`
	PhoneTag string `json:",omitempty"`
}

// Display only. Reject invalid input and prevent injected lines or bidi controls.
func phoneModel(raw string) string {
	if raw == "" || len(raw) > 512 {
		return ""
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	if err != nil || !utf8.Valid(b) {
		return ""
	}
	s := strings.Join(strings.Fields(string(b)), " ")
	if utf8.RuneCountInString(s) > 80 || strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return ""
	}
	return s
}

func (d device) id() string {
	h := sha256.Sum256(d.Digest)
	return fmt.Sprintf("%x", h[:16])
}

func pairingPath() (string, error) {
	home, err := os.UserCacheDir()
	return filepath.Join(home, "CoDirex", "pair.bin"), err
}

// Serialize Settings and server writes. pair.bin itself is replaced atomically.
func updateDevices(path string, change func(*identity) error) (identity, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return identity{}, err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return identity{}, err
	}
	defer lock.Close()
	handle := windows.Handle(lock.Fd())
	var offset windows.Overlapped
	if err = windows.LockFileEx(handle, windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &offset); err != nil {
		return identity{}, err
	}
	defer windows.UnlockFileEx(handle, 0, 1, 0, &offset)
	i, err := loadIdentity(path)
	if change == nil {
		if !os.IsNotExist(err) {
			return i, err
		}
		i, err = createIdentity()
		i.Devices = []device{}
	} else if err == nil {
		err = change(&i)
	}
	if err != nil {
		return identity{}, err
	}
	return i, saveIdentity(path, i)
}

func notifyUnpair(remove string) {
	if remove != "" {
		// Settings runs in another process. Wake every socket for this login
		// only after the encrypted record has been committed.
		if h, e := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, unpairEvent(remove)); e == nil {
			windows.SetEvent(h)
			windows.CloseHandle(h)
		}
	}
}

type deviceRow struct{ ID, Label string }

// Local Settings only. Never expose digests or management over the phone API.
func manageDevices(path, remove string) ([]deviceRow, error) {
	var i identity
	var err error
	if remove == "" {
		i, err = loadIdentity(path)
		if os.IsNotExist(err) {
			return []deviceRow{}, nil
		}
	} else {
		i, err = updateDevices(path, func(i *identity) error {
			for n, d := range i.Devices {
				if d.id() == remove {
					i.Devices = append(i.Devices[:n], i.Devices[n+1:]...)
					return nil
				}
			}
			return errors.New("Device no longer paired.")
		})
	}
	if err != nil {
		return nil, err
	}
	notifyUnpair(remove)
	rows := []deviceRow{}
	for _, d := range i.Devices {
		label := "Existing phone"
		if d.PairedAt != 0 {
			label = fmt.Sprintf("%s  |  %s  |  %s", d.Address, time.Unix(d.PairedAt, 0).Format("2006-01-02 15:04"), d.id()[28:])
		}
		if d.Model != "" {
			label = fmt.Sprintf("%s · %s", d.Model, d.id()[28:])
			if d.PairedAt != 0 {
				label += fmt.Sprintf("\n%s · %s", d.Address, time.Unix(d.PairedAt, 0).Format("2006-01-02 15:04"))
			}
		}
		rows = append(rows, deviceRow{d.id(), label})
	}
	return rows, nil
}

func unpairEvent(id string) *uint16 {
	return windows.StringToUTF16Ptr("Local\\CoDirex.Unpair." + id)
}

func deviceCommand(args []string) error {
	path, err := pairingPath()
	if err != nil {
		return err
	}
	// A newly installed Settings can run before the first upgraded launch.
	legacy := filepath.Join(filepath.Dir(filepath.Dir(path)), "DirectCodex")
	if _, err := os.Stat(legacy); err == nil {
		if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
			return errors.New("Conflicting CoDirex data folders.")
		}
		path = filepath.Join(legacy, "pair.bin")
	}
	remove := ""
	if len(args) == 2 && args[0] == "--codirex-unpair" && len(args[1]) == 32 {
		remove = args[1]
	} else if len(args) != 1 || args[0] != "--codirex-devices" {
		return errors.New("Invalid device command.")
	}
	rows, err := manageDevices(path, remove)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(rows)
}
