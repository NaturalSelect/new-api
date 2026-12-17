package datamasking

import (
	"crypto/rand"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func testRootKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, 32)
	_, err := rand.Read(key)
	require.NoError(t, err)
	return key
}

func TestMasker_RulesAndRoundTrip(t *testing.T) {
	root := testRootKey(t)
	m, err := NewMasker(root, 42)
	require.NoError(t, err)

	cases := []struct {
		name     string
		input    string
		masked   bool
		contains string
	}{
		{name: "phone", input: "call me at 13800138000 today", masked: true, contains: "13800138000"},
		{name: "idcard", input: "id 110101199001011234", masked: true, contains: "110101199001011234"},
		{name: "apikey", input: "key sk-abcdefghijklmnopqrstuvwxyz1234", masked: true, contains: "sk-abcdefghijklmnopqrstuvwxyz1234"},
		{name: "connstr", input: "postgres://user:secret@db.example.com:5432/app", masked: true, contains: "postgres://user:secret@db.example.com:5432/app"},
		{name: "password", input: "password=supersecretpass", masked: true, contains: "supersecretpass"},
		{name: "pem", input: "-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQE\n-----END PRIVATE KEY-----", masked: true, contains: "MIIEvQIBADANBgkqhkiG9w0BAQE"},
		{name: "ip", input: "host 10.20.30.40 and 2001:db8::1", masked: true, contains: "10.20.30.40"},
		{name: "tz", input: "tz Asia/Shanghai Asia/Hong_Kong", masked: true, contains: "Asia/Shanghai"},
		{name: "locale", input: "locale zh-CN zh_CN zh-Hans", masked: true, contains: "zh-CN"},
		{name: "allowlist_unchanged", input: "127.0.0.1 localhost 0.0.0.0 ::1", masked: false},
		{name: "email_disabled", input: "alice@example.com", masked: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, changed, err := m.MaskText(tc.input)
			require.NoError(t, err)
			require.Equal(t, tc.masked, changed)
			if tc.masked {
				require.NotContains(t, out, tc.contains)
				require.Contains(t, out, TokenPrefix)
				restored, rChanged := m.RestoreText(out)
				require.True(t, rChanged)
				require.Equal(t, tc.input, restored)
			} else {
				require.Equal(t, tc.input, out)
			}
		})
	}
}

func TestMasker_PhoneLengthAndDeterminism(t *testing.T) {
	root := testRootKey(t)
	m1, err := NewMasker(root, 7)
	require.NoError(t, err)
	m2, err := NewMasker(root, 7)
	require.NoError(t, err)
	other, err := NewMasker(root, 8)
	require.NoError(t, err)

	tok1, changed, err := m1.MaskText("13800138000")
	require.NoError(t, err)
	require.True(t, changed)
	require.Len(t, tok1, 33)

	tok2, _, err := m2.MaskText("13800138000")
	require.NoError(t, err)
	require.Equal(t, tok1, tok2)

	tokOther, _, err := other.MaskText("13800138000")
	require.NoError(t, err)
	require.NotEqual(t, tok1, tokOther)

	// Cross-token isolation: other cannot decrypt tok1
	restoredOther, rChanged := other.RestoreText(tok1)
	require.False(t, rChanged)
	require.Equal(t, tok1, restoredOther)

	replacement := "A]"
	if tok1[len(tok1)-2] == 'A' {
		replacement = "B]"
	}
	tampered := tok1[:len(tok1)-2] + replacement
	restoredTampered, rChanged := m1.RestoreText(tampered)
	require.False(t, rChanged)
	require.Equal(t, tampered, restoredTampered)
}

func TestMasker_LiteralProtectionAndSingleLayerRestore(t *testing.T) {
	root := testRootKey(t)
	m, err := NewMasker(root, 1)
	require.NoError(t, err)

	innerTok, _, err := m.MaskText("13800138000")
	require.NoError(t, err)

	// Client sends a literal token in plaintext; MaskText wraps it, RestoreText unwraps once back to innerTok.
	masked, changed, err := m.MaskText("literal " + innerTok)
	require.NoError(t, err)
	require.True(t, changed)
	require.NotContains(t, masked, innerTok)

	restored, rChanged := m.RestoreText(masked)
	require.True(t, rChanged)
	require.Equal(t, "literal "+innerTok, restored)
}

func TestMasker_ConcurrentRoundTrip(t *testing.T) {
	root := testRootKey(t)
	m, err := NewMasker(root, 99)
	require.NoError(t, err)

	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			in := "user 13800138000 ip 10.0.0.5 key sk-1234567890abcdef1234"
			masked, changed, err := m.MaskText(in)
			require.NoError(t, err)
			require.True(t, changed)
			restored, rChanged := m.RestoreText(masked)
			require.True(t, rChanged)
			require.Equal(t, in, restored)
		}()
	}
	wg.Wait()
}

func TestTrailingPrefixStart(t *testing.T) {
	require.Equal(t, -1, TrailingPrefixStart("hello world"))
	require.Equal(t, -1, TrailingPrefixStart("ok [~1Pabc] done"))
	require.Equal(t, 3, TrailingPrefixStart("ok [~1Pabc"))
	require.Equal(t, 3, TrailingPrefixStart("ok [~1"))
	require.Equal(t, 3, TrailingPrefixStart("ok [~"))
	require.Equal(t, 3, TrailingPrefixStart("ok ["))
	require.True(t, strings.HasPrefix("ok [~1Pabc"[TrailingPrefixStart("ok [~1Pabc"):], "["))
}
