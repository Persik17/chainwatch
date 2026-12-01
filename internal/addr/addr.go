// Package addr decides which chain an address belongs to, and refuses the
// ones that only look right. A typo in a wallet address is the kind of input
// error that is cheap to catch here and expensive to debug three API calls
// later.
package addr

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
)

// Kind is the address family, which decides which providers can serve it.
type Kind string

// Known address families.
const (
	KindTron Kind = "tron"
	KindEVM  Kind = "evm"
)

// ErrUnknown is returned for anything that matches no known family.
var ErrUnknown = errors.New("addr: unrecognized address format")

// ErrChecksum is returned when the shape is right but the checksum is not.
var ErrChecksum = errors.New("addr: checksum mismatch, address has a typo")

const (
	b58Alphabet  = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
	tronPrefix   = 0x41
	tronAddrLen  = 34
	tronRawBytes = 25 // 1 prefix + 20 payload + 4 checksum
)

var evmRe = regexp.MustCompile(`^0x[0-9a-fA-F]{40}$`)

// Address is a validated address together with the family it belongs to.
type Address struct {
	Value string
	Kind  Kind
}

// Parse validates an address and reports which chain family it belongs to.
//
// EVM addresses are lowercased rather than checksummed: EIP-55 needs keccak256,
// which is not in the standard library, and pulling a dependency in to catch a
// class of typo that the explorer will reject anyway is a bad trade. TRON gets
// full base58check validation because that only needs sha256.
func Parse(s string) (Address, error) {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return Address{}, fmt.Errorf("%w: empty", ErrUnknown)

	case evmRe.MatchString(s):
		return Address{Value: strings.ToLower(s), Kind: KindEVM}, nil

	case len(s) == tronAddrLen && s[0] == 'T':
		if err := validateTron(s); err != nil {
			return Address{}, err
		}
		return Address{Value: s, Kind: KindTron}, nil

	default:
		return Address{}, fmt.Errorf("%w: %q", ErrUnknown, s)
	}
}

// validateTron runs base58check: decode, split off the trailing four bytes,
// and confirm they are the first four bytes of the double sha256 of the rest.
func validateTron(s string) error {
	raw, err := base58Decode(s)
	if err != nil {
		return err
	}
	if len(raw) != tronRawBytes {
		return fmt.Errorf("%w: decoded to %d bytes, want %d", ErrUnknown, len(raw), tronRawBytes)
	}
	if raw[0] != tronPrefix {
		return fmt.Errorf("%w: prefix 0x%02x is not mainnet", ErrUnknown, raw[0])
	}

	body, want := raw[:len(raw)-4], raw[len(raw)-4:]
	first := sha256.Sum256(body)
	second := sha256.Sum256(first[:])

	for i := range want {
		if want[i] != second[i] {
			return ErrChecksum
		}
	}
	return nil
}

// base58Decode turns a base58 string into its byte form, preserving the
// leading zero bytes that base58 encodes as '1'.
func base58Decode(s string) ([]byte, error) {
	num := new(big.Int)
	radix := big.NewInt(58)

	for _, r := range s {
		idx := strings.IndexRune(b58Alphabet, r)
		if idx < 0 {
			return nil, fmt.Errorf("%w: %q is not a base58 character", ErrUnknown, string(r))
		}
		num.Mul(num, radix)
		num.Add(num, big.NewInt(int64(idx)))
	}

	zeros := 0
	for _, r := range s {
		if r != '1' {
			break
		}
		zeros++
	}

	return append(make([]byte, zeros), num.Bytes()...), nil
}
