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

func TestMasker_AccessCredentials(t *testing.T) {
	m, err := NewMasker(testRootKey(t), 7)
	require.NoError(t, err)
	const sample = "CAK" + "ABCDEFGHIJKLMNOP"
	for _, tc := range []struct{ prefix, value, suffix string }{
		{"key: ", sample, "."},
		{`access-key = "`, sample, `"`},
		{`access-key = "`, "example value,with;punctuation", `"`},
		{"access_key=", "opaque_value", "&region=west"},
		{"accessKey: '", "example one", "'"},
		{`{"secretKey":"`, `part\"one two`, `"}`},
		{"export AWS_ACCESS_KEY_ID=", "example_value", "\n"},
		{"AWS_SECRET_ACCESS_KEY=", "example_value", ""},
		{"--secret-key ", "example_value", " --verbose"},
		{"--access-key=", "example_value", ""},
		{"--ak ", "example_value", ""},
		{"SK=", "example_value", ""},
		{"api-key: ", "example_value", ""},
		{"accessToken=", "example_value", ""},
		{"dbPassword=", "opaque[value]", ""},
		{"DB_PASSWORD=", "=abc123", ""},
		{"DB_PASSWORD=", ":abc123", " next=keep"},
		{`asynqRedisPassword = "`, strings.Repeat("test", 16) + "+/=", `"`},
		{"clientSecret: ", "example_value", ""},
		{`accessKey="`, "prefix " + sample + " suffix", `"`},
	} {
		t.Run(tc.prefix+tc.value, func(t *testing.T) {
			input := tc.prefix + tc.value + tc.suffix
			out, changed, err := m.MaskText(input)
			require.NoError(t, err)
			require.True(t, changed)
			require.Equal(t, tc.prefix+"<masked>"+tc.suffix, reLiteral.ReplaceAllString(out, "<masked>"))
			restored, ok := m.RestoreText(out)
			require.True(t, ok)
			require.Equal(t, input, restored)
		})
	}

	for _, input := range []string{
		"prefix_" + sample, sample + "Z", "CAKSHORT", "ABCDEFGHIJKLMNOPQRS",
		"task=example_value", "access-key-file=path.conf", "access_key_count=123456",
		"requestId=example_value", "access key in prose", `access_key=""`,
	} {
		out, changed, err := m.MaskText(input)
		require.NoError(t, err)
		require.False(t, changed, input)
		require.Equal(t, input, out)
	}
}

func TestMasker_CredentialFieldNames(t *testing.T) {
	m, err := NewMasker(testRootKey(t), 7)
	require.NoError(t, err)
	for _, name := range []string{
		"Authorization", "proxy_authorization", "X-Auth-Token", "Cookie", "Set-Cookie",
		"sessionId", "session_token", "REFRESH_TOKEN", "id-token", "clientSecret",
		"security_token", "stsToken", "access_key_secret", "AWS_SESSION_TOKEN",
		"private-key", "signingKey", "encryption_key", "master_key", "dsn", "DATABASE_URL",
		"connectionString", "redis-url", "webhookUrl", "webhook_secret", "bot_token",
		"signature", "X-Amz-Signature", "presigned_url", "kubeconfig", "client-key-data",
		"serviceAccountToken", "sk",
		"app.api_key", "auth:apiKey", "myAccess_token", "app.secret_key", "db.password",
		"db.PASSWD", "db/pWd", "custom.secret",
	} {
		t.Run(name, func(t *testing.T) {
			const value = "123"
			masked, changed, err := m.MaskField(name, value)
			require.NoError(t, err)
			require.True(t, changed)
			require.Equal(t, "*", reLiteral.ReplaceAllString(masked, "*"))
			restored, ok := m.RestoreText(masked)
			require.True(t, ok)
			require.Equal(t, value, restored)

			prefix := `"` + name + `": "`
			text, changed, err := m.MaskText(prefix + value + `"`)
			require.NoError(t, err)
			require.True(t, changed)
			require.Equal(t, prefix+masked+`"`, text)
		})
	}
	for _, name := range []string{
		"key", "id", "code", "token", "name", "url", "path", "value", "username", "email",
		"sessionTimeout", "public_key", "signatureAlgorithm", "thoughtSignature", "thought_signature",
		"thought-signature", "token_count", "max_tokens", "cookie_policy", "requestId", "key_id",
		"db.password_hint", "app.api_key_count", "myAccess_token_expiry",
	} {
		_, changed, err := m.MaskField(name, "keep_me")
		require.NoError(t, err)
		require.False(t, changed, name)
		_, changed, err = m.MaskText(name + "=keep_me")
		require.NoError(t, err)
		require.False(t, changed, name)
	}
}

func TestMasker_CredentialContexts(t *testing.T) {
	m, err := NewMasker(testRootKey(t), 7)
	require.NoError(t, err)
	for _, tc := range []struct{ input, masked string }{
		{"Authorization: Bearer short\r\nAccept: application/json", "Authorization: *\r\nAccept: application/json"},
		{`curl -H 'Proxy-Authorization: Basic dTpw' -v`, `curl -H 'Proxy-Authorization: *' -v`},
		{"Cookie: a=foo; b=bar\nSet-Cookie: c=baz; HttpOnly", "Cookie: *\nSet-Cookie: *"},
		{`Cookie="a=foo; b=bar"`, `Cookie="*"`},
		{`Cookie: sid="quoted"; second=abc`, `Cookie: *`},
		{`curl -H 'Cookie: sid="example"; second=foo' /test`, `curl -H 'Cookie: *' /test`},
		{`curl -H 'Cookie: sid="a"; tail=\' -H 'Accept: text/plain' /test`, `curl -H 'Cookie: *' -H 'Accept: text/plain' /test`},
		{`curl -H "Cookie: sid=\"example\"; second=foo" /test`, `curl -H "Cookie: *" /test`},
		{`curl --header 'Authorization: Digest username="user", response="value"' -H 'Accept: text/plain'`, `curl --header 'Authorization: *' -H 'Accept: text/plain'`},
		{`curl -H 'X-Api-Key: "abc" def' -H "Set-Cookie: sid='foo'; Secure" /test`, `curl -H 'X-Api-Key: *' -H "Set-Cookie: *" /test`},
		{`Authorization: Digest username="user", response="value"`, `Authorization: *`},
		{`redis-cli -a localhost ping`, `redis-cli -a * ping`},
		{"Basic dTpw", "Basic *"},
		{"Basic authentication", "Basic authentication"},
		{"https://user:pass@example.org/project.git", "https://*@example.org/project.git"},
		{"https://opaque@example.org/project.git", "https://*@example.org/project.git"},
		{"https://example.org/a?X-Amz-Credential=u%2Fdate&X-Amz-Signature=abc&x=1", "https://example.org/a?X-Amz-Credential=*&X-Amz-Signature=*&x=1"},
		{"https://example.org/a?token=abc&sig=xyz&key=def&order=asc", "https://example.org/a?token=*&sig=*&key=*&order=asc"},
		{"presigned_url=https://example.org/a?x=1&signature=abc", "presigned_url=*"},
		{`webhook_url="https://example.org/secret?token=abc&x=1"`, `webhook_url="*"`},
		{`https://example.org/?authorization=user&format=json`, `https://example.org/?authorization=*&format=json`},
		{`https://example.org/?refresh%5Ftoken=abc&format=json`, `https://example.org/?refresh%5Ftoken=*&format=json`},
		{"connection_string=Server=local;User ID=me;Password=x", "connection_string=*"},
		{`curl -fsS -u 'user:a b' /path`, `curl -fsS -u '*' /path`},
		{`curl --user=test:example -v`, `curl --user=* -v`},
		{`redis-cli -h localhost -a "example value" ping`, `redis-cli -h localhost -a "*" ping`},
		{`git status -u all; ls -a /tmp`, `git status -u all; ls -a /tmp`},
		{`ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFOOTEST keep`, `ssh-ed25519 * keep`},
	} {
		t.Run(tc.input, func(t *testing.T) {
			out, changed, err := m.MaskText(tc.input)
			require.NoError(t, err)
			require.Equal(t, tc.masked, reLiteral.ReplaceAllString(out, "*"))
			require.Equal(t, tc.input != tc.masked, changed)
			restored, ok := m.RestoreText(out)
			require.Equal(t, changed, ok)
			require.Equal(t, tc.input, restored)
		})
	}
}

func TestMasker_CandidateBoundaries(t *testing.T) {
	m, err := NewMasker(testRootKey(t), 7)
	require.NoError(t, err)
	const phone = "138" + "12345678"
	const id = "110105" + "19920101" + "001X"
	const prefix = "2026-12-25T10:45:38Z level=info status=200\r\n"
	for _, tc := range []struct{ name, input, want string }{
		{"digits", phone + " / " + id + " / " + id[:17] + "0", "* / * / *"},
		{"longer digits", "0" + phone + " " + id + "1", "0" + phone + " " + id + "1"},
		{"addresses", "1.2.3.4 127.0.0.1 1.2.3.4.5 ::1 ::ab 2001:abcd:0:1:2:3:4:5", "* 127.0.0.1 1.2.3.4.5 ::1 * *"},
		{"shortest key", "xoxb-" + "abcdefghij", "*"},
		{"nested JSON text", `  [{"app.api_key":[{"v":"part\"one"},"two"],"phone":` + phone + `}]`, `  [{"app.api_key":[{"v":"*"},"*"],"phone":*}]`},
		{"quoted field", prefix + `请求: {"sk" : "123", "status":200}`, prefix + `请求: {"sk" : "*", "status":200}`},
		{"indented header", prefix + "  Cookie: a=1; b=2\nnext", prefix + "  Cookie: *\nnext"},
		{"inline header", `info Cookie: a=1' next`, `info Cookie: *' next`},
		{"unicode fold", "sK=123 paſſword=abc", "sK=* paſſword=*"},
		{"flag", prefix + "--access-key abc", prefix + "--access-key *"},
		{"multiline bearer", "BEARER\n" + strings.Repeat("x", 16), "BEARER\n*"},
		{"connection schemes", `https://example.org "mongodb+srv://db/app" rediss://cache`, `https://example.org "*" *`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, changed, err := m.MaskText(tc.input)
			require.NoError(t, err)
			require.Equal(t, tc.want, reLiteral.ReplaceAllString(out, "*"))
			restored, ok := m.RestoreText(out)
			require.Equal(t, changed, ok)
			require.Equal(t, tc.input, restored)
		})
	}
}

func TestMasker_Betterleaks(t *testing.T) {
	m, err := NewMasker(testRootKey(t), 7)
	require.NoError(t, err)
	const npm = "npm_" + "Ab1Cd2Ef3Gh4Ij5Kl6Mn7Op8Qr9St0Uv1Wx2"
	const stripe = "rk_test_" + "t7Rf3Km5Pw9Qs4Vz6Jx2"
	const generic = "Fh9Rm2kNpW3Zx8tQvB7sYg6jLd4Cw5aU"
	for _, tc := range []struct{ name, input, want string }{
		{"npm", npm, "*"},
		{"utf8 and repeated values", "凭据： " + npm + "\r\n第二行 " + stripe + " " + npm, "凭据： *\r\n第二行 * *"},
		{"generic credential", `genericToken = "` + generic + `"`, `genericToken = "*"`},
		{"allow markers", npm + " # betterleaks:allow gitleaks:allow", "* # betterleaks:allow gitleaks:allow"},
		{"overlap", `access-key="prefix ` + stripe + ` suffix"`, `access-key="*"`},
		{"ordinary IDs", "requestId=" + generic + " commit=65c424bbc4be8d1c7d4dafc701812c0968f379df", ""},
		{"package names", "npm_install npm_config_registry stripe test keys", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, changed, err := m.MaskText(tc.input)
			require.NoError(t, err)
			if tc.want == "" {
				require.False(t, changed)
				require.Equal(t, tc.input, out)
				return
			}
			require.True(t, changed)
			require.Equal(t, tc.want, reLiteral.ReplaceAllString(out, "*"))
			restored, ok := m.RestoreText(out)
			require.True(t, ok)
			require.Equal(t, tc.input, restored)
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
			in += " rk_test_" + "t7Rf3Km5Pw9Qs4Vz6Jx2"
			masked, changed, err := m.MaskText(in)
			require.NotContains(t, masked, "rk_test_")
			require.NoError(t, err)
			require.True(t, changed)
			restored, rChanged := m.RestoreText(masked)
			require.True(t, rChanged)
			require.Equal(t, in, restored)
		}()
	}
	wg.Wait()
}

func BenchmarkMaskText(b *testing.B) {
	m, err := NewMasker(make([]byte, 32), 7)
	require.NoError(b, err)
	const line = "Read the server logs and explain why the last request timed out.\n"
	_, _, err = m.MaskText(line)
	require.NoError(b, err)
	for _, tc := range []struct {
		name   string
		size   int
		line   string
		suffix string
	}{
		{"short", len(line), line, ""},
		{"64KiB", 64 << 10, line, ""},
		{"1MiB", 1 << 20, line, ""},
		{"1MiBWithToken", 1 << 20, line, "\nresult: rk_test_" + "t7Rf3Km5Pw9Qs4Vz6Jx2"},
		{"1MiBLogs", 1 << 20, "2026-12-25T10:45:38Z level=info method=POST path=/v1/chat/completions status=200 duration=3.18ms\n", "\naccess-key = \"example\""},
	} {
		b.Run(tc.name, func(b *testing.B) {
			text := strings.Repeat(tc.line, tc.size/len(tc.line)+1)[:tc.size-len(tc.suffix)] + tc.suffix
			b.SetBytes(int64(len(text)))
			b.ReportAllocs()
			for b.Loop() {
				if _, changed, err := m.MaskText(text); err != nil || changed != (tc.suffix != "") {
					b.Fatalf("unexpected masking result: changed=%t err=%v", changed, err)
				}
			}
		})
	}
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
