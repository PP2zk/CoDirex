package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type identity struct {
	Cert, Key, TokenHash []byte
	Devices              []device
}

func createIdentity() (identity, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return identity{}, err
	}
	key, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return identity{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return identity{}, err
	}
	now := time.Now()
	template := &x509.Certificate{Subject: pkix.Name{CommonName: "CoDirex"}, SerialNumber: serial, NotBefore: now.Add(-24 * time.Hour), NotAfter: now.AddDate(5, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, &k.PublicKey, k)
	return identity{Cert: cert, Key: key}, err
}
func (i *identity) tlsConfig() (*tls.Config, error) {
	key, err := x509.ParseECPrivateKey(i.Key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(i.Cert)
	if err != nil || !key.PublicKey.Equal(cert.PublicKey) || time.Now().After(cert.NotAfter) {
		return nil, errors.New("Invalid PC certificate. Reset pairing and try again.")
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{i.Cert}, PrivateKey: key}}}, nil
}

// DPAPI binds the stored private key and token digest to this Windows user.
func protect(data []byte, encrypt bool) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("Empty pairing record.")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	var err error
	if encrypt {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return bytes.Clone(unsafe.Slice(out.Data, out.Size)), nil
}
func loadIdentity(file string) (identity, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return identity{}, err
	}
	plain, err := protect(b, false)
	if err != nil {
		return identity{}, err
	}
	var i identity
	if err = json.Unmarshal(plain, &i); err != nil {
		return identity{}, err
	}
	if i.TokenHash != nil {
		i.Devices = append(i.Devices, device{Digest: i.TokenHash})
		i.TokenHash = nil
	}
	if i.Devices == nil {
		return identity{}, errors.New("Missing device list.")
	}
	for _, d := range i.Devices {
		if len(d.Digest) != sha256.Size {
			return identity{}, errors.New("Invalid pairing record.")
		}
	}
	return i, nil
}
func saveIdentity(file string, i identity) error {
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	plain, err := json.Marshal(i)
	if err != nil {
		return err
	}
	protected, err := protect(plain, true)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(file), "pair-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(protected)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), file)
}

func confirm(ctx context.Context, code, ip string) bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	deadline, _ := ctx.Deadline()
	cmd := exec.CommandContext(ctx, filepath.Join(filepath.Dir(exe), "CoDirexLauncher.exe"), "-PairPhone")
	cmd.Stdin = strings.NewReader(fmt.Sprintf("%s\n%s\n%d\n", ip, code, deadline.Unix()))
	_ = cmd.Run()
	return cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 42
}

// Commit to the phone secret before either side can
// choose its contribution in response to the other's short authentication code.
func pairHash(der []byte, token, challenge string) []byte {
	h := sha256.New()
	h.Write([]byte("CoDirex PIN v1:"))
	h.Write(der)
	h.Write([]byte(token))
	h.Write([]byte(challenge))
	return h.Sum(nil)
}

func pairCode(der []byte, token, challenge string) string {
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(pairHash(der, token, challenge))%1000000)
}

// This hint can select a record to rotate after approval, never authorize access.
func phoneHint(raw string) string {
	if len(raw) != 43 {
		return ""
	}
	tag, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	if err != nil || len(tag) != 32 {
		return ""
	}
	digest := sha256.Sum256(tag)
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

type pairRequest struct {
	model                                          string
	phoneTag                                       string
	Commitment, Token, Challenge, ReplacementProof string
	Cancel                                         bool
}

// Bind replacement to this PC, fresh phone token and single-use challenge.
// An address, device label or reusable device ID is never proof.
func (r pairRequest) replaces(cert, digest []byte) bool {
	if r.ReplacementProof == "" {
		return false
	}
	mac := hmac.New(sha256.New, digest)
	mac.Write([]byte("CoDirex replace v1:"))
	mac.Write(cert)
	mac.Write([]byte(r.Token))
	mac.Write([]byte(r.Challenge))
	return hmac.Equal([]byte(r.ReplacementProof), []byte(base64.RawURLEncoding.EncodeToString(mac.Sum(nil))))
}

type pairing struct {
	sync.Mutex
	identity
	approve                                      func(context.Context, string, string) bool
	file                                         string
	pending, challenge, address, denied, failure string
	stop                                         context.CancelFunc
	until, next                                  time.Time
}

func (i identity) contains(hash []byte) bool {
	found := 0
	for _, d := range i.Devices {
		found |= subtle.ConstantTimeCompare(d.Digest, hash)
	}
	return found == 1
}

// Recheck the encrypted record to honor revocations without restarting.
func (p *pairing) refresh() bool {
	if p.file == "" {
		return true
	}
	i, err := loadIdentity(p.file)
	if err != nil || !bytes.Equal(i.Cert, p.Cert) {
		return false
	}
	p.identity = i
	return true
}
func (p *pairing) allowed(token string) bool {
	return p.access(token) == 200
}

// Only a successfully read device list can confirm an obsolete login.
func (p *pairing) access(token string) int {
	return p.accessWithPhone(token, "", "", "")
}

// Only upgrade a stored label when this authenticated phone also reports the matching old code.
func (i identity) phoneUpdate(hash []byte, tag, model, code string) (int, device) {
	index := -1
	for n, d := range i.Devices {
		if d.PhoneTag == tag {
			tag = ""
		}
		if bytes.Equal(d.Digest, hash) {
			index = n
		}
	}
	if index >= 0 {
		d := i.Devices[index]
		if d.PhoneTag != "" {
			tag = ""
		}
		if d.Model == model || (d.Model != "" && d.Model != code) {
			model = ""
		}
		if tag != "" || model != "" {
			if tag != "" {
				d.PhoneTag = tag
			}
			if model != "" {
				d.Model = model
			}
			return index, d
		}
	}
	return -1, device{}
}

func (p *pairing) accessWithPhone(token, tag, model, code string) int {
	h := sha256.Sum256([]byte(token))
	p.Lock()
	defer p.Unlock()
	if !p.refresh() {
		return 503
	}
	if !p.contains(h[:]) {
		return 401
	}
	if (tag != "" || model != "") && p.file != "" {
		if n, _ := p.phoneUpdate(h[:], tag, model, code); n < 0 {
			return 200
		}
		i, err := updateDevices(p.file, func(i *identity) error {
			n, d := i.phoneUpdate(h[:], tag, model, code)
			if n < 0 || !bytes.Equal(i.Cert, p.Cert) {
				return errors.New("Pairing changed")
			}
			i.Devices[n] = d
			return nil
		})
		if err == nil {
			p.identity = i
		} else if !p.refresh() {
			return 503
		} else if !p.contains(h[:]) {
			return 401
		}
	}
	return 200
}
func (p *pairing) decline(reason string) {
	if p.stop != nil {
		p.stop()
		p.stop = nil
	}
	p.denied, p.failure = p.pending, reason
	p.pending = ""
	p.next = time.Now().Add(3 * time.Second)
}

func (p *pairing) pair(req pairRequest, ip string) (int, object) {
	enc := base64.RawURLEncoding.Strict()
	p.Lock()
	defer p.Unlock()
	if !p.refresh() {
		return fail(503, "Pairing data unavailable. Restart CoDirex.")
	}
	h := sha256.Sum256([]byte(req.Token))
	if req.Token != "" && p.contains(h[:]) {
		return 200, object{"ok": true}
	}
	if b, err := enc.DecodeString(req.Commitment); err != nil || len(b) != 32 || len(req.Commitment) != 43 {
		return fail(400, "Update CoDirex on both devices to pair with a PIN.")
	}
	if p.pending != "" && !time.Now().Before(p.until) {
		p.decline("Pairing expired. Try again.")
	}
	if req.Commitment == p.denied {
		return fail(403, p.failure)
	}
	if p.pending != "" && (p.pending != req.Commitment || p.address != ip) {
		return fail(409, "Another pairing request is waiting.")
	}
	if req.Token == "" && req.Challenge == "" && !req.Cancel {
		if p.pending == "" {
			if time.Now().Before(p.next) {
				return fail(429, "Wait a moment before pairing again.")
			}
			p.pending, p.address = req.Commitment, ip
			var nonce [32]byte
			rand.Read(nonce[:])
			p.challenge = enc.EncodeToString(nonce[:])
			p.until = time.Now().Add(15 * time.Second)
		}
		return 202, object{"pending": true, "challenge": p.challenge, "canReplace": true}
	}
	if p.pending == "" || req.Challenge != p.challenge {
		return fail(408, "Pairing expired. Try again.")
	}
	if key, err := enc.DecodeString(req.Token); err != nil || len(key) != 32 || len(req.Token) != 43 || enc.EncodeToString(pairHash(nil, req.Token, "")) != p.pending {
		return fail(400, "Invalid pairing key.")
	}
	if req.Cancel {
		p.decline("Pairing cancelled.")
		return 200, object{"ok": true}
	}
	if p.stop == nil {
		p.until = time.Now().Add(2 * time.Minute)
		ctx, stop := context.WithDeadline(context.Background(), p.until)
		p.stop = stop
		code := pairCode(p.Cert, req.Token, p.challenge)
		go func() {
			yes := p.approve(ctx, code, ip)
			p.Lock()
			defer p.Unlock()
			if ctx.Err() != nil || !time.Now().Before(p.until) {
				if p.pending == req.Commitment && p.challenge == req.Challenge {
					p.decline("Pairing expired. Try again.")
				}
				return
			}
			p.decline("Pairing was declined. Try again.")
			if !yes {
				return
			}
			var replaced string
			i, err := updateDevices(p.file, func(i *identity) error {
				if !bytes.Equal(p.Cert, i.Cert) {
					return errors.New("Computer identity changed.")
				}
				if !i.contains(h[:]) {
					next := device{Digest: h[:], Address: ip, PairedAt: time.Now().Unix(), PhoneTag: req.phoneTag, Model: req.model}
					index := -1
					for n, old := range i.Devices {
						if req.replaces(i.Cert, old.Digest) || (req.phoneTag != "" && old.PhoneTag == req.phoneTag) {
							if index >= 0 {
								return errors.New("Conflicting phone records")
							}
							index = n
						}
					}
					if index >= 0 {
						old := i.Devices[index]
						if next.Model == "" {
							next.Model = old.Model
						}
						if old.PhoneTag != "" {
							next.PhoneTag = old.PhoneTag
						}
						replaced = old.id()
						i.Devices[index] = next
						return nil
					}
					i.Devices = append(i.Devices, next)
				}
				return nil
			})
			if err != nil {
				p.failure = "Could not save pairing on the computer."
				return
			}
			p.identity = i
			notifyUnpair(replaced)
			p.next = time.Time{}
			p.denied = ""
		}()
	}
	return 202, object{"pending": true}
}
