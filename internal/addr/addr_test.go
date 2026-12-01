package addr

import (
	"errors"
	"testing"
)

func TestParseAccepts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		in    string
		kind  Kind
		value string
	}{
		{
			name:  "tron usdt contract",
			in:    "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t",
			kind:  KindTron,
			value: "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t",
		},
		{
			name:  "tron address with surrounding space",
			in:    "  TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t  ",
			kind:  KindTron,
			value: "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t",
		},
		{
			name:  "evm address",
			in:    "0xdAC17F958D2ee523a2206206994597C13D831ec7",
			kind:  KindEVM,
			value: "0xdac17f958d2ee523a2206206994597c13d831ec7",
		},
		{
			name:  "evm address already lowercase",
			in:    "0xdac17f958d2ee523a2206206994597c13d831ec7",
			kind:  KindEVM,
			value: "0xdac17f958d2ee523a2206206994597c13d831ec7",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := Parse(tc.in)
			if err != nil {
				t.Fatalf("Parse(%q) returned error: %v", tc.in, err)
			}
			if got.Kind != tc.kind {
				t.Errorf("Kind = %q, want %q", got.Kind, tc.kind)
			}
			if got.Value != tc.value {
				t.Errorf("Value = %q, want %q", got.Value, tc.value)
			}
		})
	}
}

func TestParseRejects(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want error
	}{
		{"empty", "", ErrUnknown},
		{"spaces only", "   ", ErrUnknown},
		{"evm too short", "0xdac17f958d2ee523a2206206994597c13d831ec", ErrUnknown},
		{"evm too long", "0xdac17f958d2ee523a2206206994597c13d831ec77", ErrUnknown},
		{"evm bad hex", "0xzac17f958d2ee523a2206206994597c13d831ec7", ErrUnknown},
		{"evm without prefix", "dac17f958d2ee523a2206206994597c13d831ec7", ErrUnknown},
		{"tron wrong length", "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6", ErrUnknown},
		{"tron bad base58 char", "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjL0Ot", ErrUnknown},
		{"bitcoin address", "1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNa", ErrUnknown},
		{"plain nonsense", "hello world", ErrUnknown},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if _, err := Parse(tc.in); !errors.Is(err, tc.want) {
				t.Errorf("Parse(%q) error = %v, want %v", tc.in, err, tc.want)
			}
		})
	}
}

func TestParseCatchesTronTypo(t *testing.T) {
	t.Parallel()

	// Same length, valid base58, one character changed. Only the checksum
	// catches this, which is the entire reason base58check exists.
	const typo = "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6u"

	_, err := Parse(typo)
	if !errors.Is(err, ErrChecksum) {
		t.Errorf("Parse(typo) error = %v, want ErrChecksum", err)
	}
}

func TestBase58DecodeKeepsLeadingZeros(t *testing.T) {
	t.Parallel()

	got, err := base58Decode("11z")
	if err != nil {
		t.Fatalf("base58Decode returned error: %v", err)
	}
	if len(got) != 3 || got[0] != 0 || got[1] != 0 {
		t.Errorf("base58Decode(\"11z\") = %v, want two leading zero bytes", got)
	}
}

func FuzzParseDoesNotPanic(f *testing.F) {
	f.Add("TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t")
	f.Add("0xdac17f958d2ee523a2206206994597c13d831ec7")
	f.Add("")
	f.Add("T")

	f.Fuzz(func(t *testing.T, s string) {
		// Only requirement: never panic, whatever lands in argv.
		_, _ = Parse(s)
	})
}
