// Package id generates and parses prefixed identifiers of the form
// `name_x`, where x is a Base58Check-encoded UUIDv7.
package id

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/google/uuid"
)

const (
	alphabet    = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
	checksumLen = 4
)

var (
	ErrFormat   = errors.New("id: malformed")
	ErrChecksum = errors.New("id: checksum mismatch")
)

func New(name string) string {
	return name + "_" + encode(uuid.Must(uuid.NewV7()))
}

// Parse splits s into its name and UUID, verifying the checksum. Names may
// themselves contain underscores since the Base58 alphabet never does.
func Parse(s string) (name string, u uuid.UUID, err error) {
	i := strings.LastIndexByte(s, '_')
	if i <= 0 || i == len(s)-1 {
		return "", uuid.Nil, ErrFormat
	}
	name = s[:i]

	b, err := decodeBase58(s[i+1:])
	if err != nil {
		return "", uuid.Nil, err
	}
	if len(b) != len(u)+checksumLen {
		return "", uuid.Nil, ErrFormat
	}
	payload, sum := b[:len(u)], b[len(u):]
	if !bytes.Equal(checksum(payload), sum) {
		return "", uuid.Nil, ErrChecksum
	}
	copy(u[:], payload)
	return name, u, nil
}

// Validate checks that s is a well-formed ID with the given name.
func Validate(name, s string) error {
	got, _, err := Parse(s)
	if err != nil {
		return err
	}
	if got != name {
		return fmt.Errorf("id: expected %q, got %q", name, got)
	}
	return nil
}

func encode(u uuid.UUID) string {
	return encodeBase58(append(u[:], checksum(u[:])...))
}

func checksum(payload []byte) []byte {
	first := sha256.Sum256(payload)
	second := sha256.Sum256(first[:])
	return second[:checksumLen]
}

func encodeBase58(b []byte) string {
	n := new(big.Int).SetBytes(b)
	base := big.NewInt(int64(len(alphabet)))
	mod := new(big.Int)

	var out []byte
	for n.Sign() > 0 {
		n.DivMod(n, base, mod)
		out = append(out, alphabet[mod.Int64()])
	}
	for _, c := range b {
		if c != 0 {
			break
		}
		out = append(out, alphabet[0])
	}
	slices.Reverse(out)
	return string(out)
}

func decodeBase58(s string) ([]byte, error) {
	n := new(big.Int)
	base := big.NewInt(int64(len(alphabet)))
	for _, r := range s {
		d := strings.IndexRune(alphabet, r)
		if d < 0 {
			return nil, ErrFormat
		}
		n.Mul(n, base)
		n.Add(n, big.NewInt(int64(d)))
	}

	zeros := 0
	for zeros < len(s) && s[zeros] == alphabet[0] {
		zeros++
	}
	return append(make([]byte, zeros), n.Bytes()...), nil
}
