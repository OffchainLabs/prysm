package bytesutil_test

import (
	"encoding/hex"
	"strings"
	"testing"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
)

func TestIsHex(t *testing.T) {
	tests := []struct {
		a []byte
		b bool
	}{
		{nil, false},
		{[]byte(""), false},
		{[]byte("0x"), false},
		{[]byte("0x0"), true},
		{[]byte("foo"), false},
		{[]byte("1234567890abcDEF"), false},
		{[]byte("XYZ4567890abcDEF1234567890abcDEF1234567890abcDEF1234567890abcDEF"), false},
		{[]byte("0x1234567890abcDEF1234567890abcDEF1234567890abcDEF1234567890abcDEF"), true},
		{[]byte("1234567890abcDEF1234567890abcDEF1234567890abcDEF1234567890abcDEF"), false},
	}
	for _, tt := range tests {
		isHex := bytesutil.IsHex(tt.a)
		assert.Equal(t, tt.b, isHex)
	}
}

func TestDecodeHexWithLength_Root(t *testing.T) {
	tests := []struct {
		name  string
		input string
		valid bool
	}{
		{
			name:  "correct format",
			input: "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2",
			valid: true,
		},
		{
			name:  "root too small",
			input: "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f",
			valid: false,
		},
		{
			name:  "root too big",
			input: "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f22",
			valid: false,
		},
		{
			name:  "empty root",
			input: "",
			valid: false,
		},
		{
			name:  "no 0x prefix",
			input: "cf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2",
			valid: false,
		},
		{
			name:  "invalid characters",
			input: "0xzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz",
			valid: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := bytesutil.DecodeHexWithLength(tt.input, fieldparams.RootLength)
			if tt.valid {
				assert.NoError(t, err)
			} else {
				assert.Equal(t, true, err != nil)
			}
		})
	}
}

func TestDecodeHex32(t *testing.T) {
	tests := []struct {
		name  string
		input string
		valid bool
	}{
		{"correct format", "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2", true},
		{"too small", "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f", false},
		{"too big", "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f22", false},
		{"empty", "", false},
		{"no 0x prefix", "cf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2", false},
		{"invalid characters", "0xzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := bytesutil.DecodeHex32(tt.input)
			if !tt.valid {
				assert.Equal(t, true, err != nil)
				assert.Equal(t, [32]byte{}, out, "the zero array should be returned on error")
				return
			}

			assert.NoError(t, err)
			assert.Equal(t, tt.input, "0x"+hex.EncodeToString(out[:]))
		})
	}
}

func TestDecodeHex48(t *testing.T) {
	tests := []struct {
		name  string
		input string
		valid bool
	}{
		{"correct format", "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2aabbccddeeff00112233445566778899", true},
		{"too small", "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2aabbccddeeff0011223344556677889", false},
		{"too big", "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2aabbccddeeff0011223344556677889900", false},
		{"empty", "", false},
		{"no 0x prefix", "cf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2", false},
		{"invalid characters", "0xzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := bytesutil.DecodeHex48(tt.input)
			if !tt.valid {
				assert.Equal(t, true, err != nil)
				assert.Equal(t, [48]byte{}, out, "the zero array should be returned on error")
				return
			}

			assert.NoError(t, err)
			assert.Equal(t, tt.input, "0x"+hex.EncodeToString(out[:]))
		})
	}
}

func TestShortRoot(t *testing.T) {
	t.Run("nil", func(t *testing.T) {
		assert.Equal(t, "", bytesutil.ShortRoot([]byte(nil)))
	})

	t.Run("6 bytes or fewer", func(t *testing.T) {
		assert.Equal(t, "0x34c0e0", bytesutil.ShortRoot([]byte{0x34, 0xc0, 0xe0}))
		assert.Equal(t, "0x34c0e0a6b7c8", bytesutil.ShortRoot([]byte{0x34, 0xc0, 0xe0, 0xa6, 0xb7, 0xc8}))
	})

	t.Run("32-byte slice", func(t *testing.T) {
		root := [32]byte{0x34, 0xc0, 0xe0, 0xa6, 0xb7, 0xc8, 0xd9, 0xea}
		assert.Equal(t, "0x34c0e0a6b7c8...", bytesutil.ShortRoot(root[:]))
	})

	t.Run("32-byte array", func(t *testing.T) {
		root := [32]byte{0x34, 0xc0, 0xe0, 0xa6, 0xb7, 0xc8, 0xd9, 0xea}
		assert.Equal(t, "0x34c0e0a6b7c8...", bytesutil.ShortRoot(root))
	})
}

func TestFullRoot(t *testing.T) {
	t.Run("nil", func(t *testing.T) {
		assert.Equal(t, "", bytesutil.FullRoot([]byte(nil)))
	})

	t.Run("32-byte slice", func(t *testing.T) {
		root := [32]byte{0x34, 0xc0}
		assert.Equal(t, "0x34c0"+strings.Repeat("00", 30), bytesutil.FullRoot(root[:]))
	})

	t.Run("32-byte array", func(t *testing.T) {
		root := [32]byte{0x34, 0xc0}
		assert.Equal(t, "0x34c0"+strings.Repeat("00", 30), bytesutil.FullRoot(root))
	})
}
