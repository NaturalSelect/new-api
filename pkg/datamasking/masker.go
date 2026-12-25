package datamasking

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/betterleaks/betterleaks/v2/config"
	"github.com/betterleaks/betterleaks/v2/scan"
	"github.com/betterleaks/betterleaks/v2/sources"
	"github.com/tidwall/gjson"
	"github.com/tink-crypto/tink-go/v2/daead/subtle"
	"golang.org/x/crypto/hkdf"
)

const (
	TokenPrefix  = "[~1P"
	TokenSuffix  = "]"
	MaxJSONDepth = 64

	aesSIVKeySize = 64
	aesSIVTagSize = 16
	minTokenLen   = len(TokenPrefix) + 22 + len(TokenSuffix) // >= 16 bytes -> >= 22 base64url chars
)

var (
	ErrInvalidRootKey = errors.New("datamasking: invalid root key")
	ErrInvalidTokenID = errors.New("datamasking: invalid token id")
)

const (
	catPEM      = "PEM"
	catAPIKEY   = "APIKEY"
	catTOKEN    = "TOKEN"
	catCONNSTR  = "CONNSTR"
	catPASSWORD = "PASSWORD"
	catIDCARD   = "IDCARD"
	catPHONE    = "PHONE"
	catIP       = "IP"
	catTZ       = "TZ"
	catLOCALE   = "LOCALE"
	catLITERAL  = "LITERAL"
)

var restoreCategories = []string{
	catIDCARD,
	catIP,
	catAPIKEY,
	catTOKEN,
	catPEM,
	catCONNSTR,
	catPASSWORD,
	catTZ,
	catLOCALE,
	catLITERAL,
}

var defaultAllowlist = map[string]struct{}{
	"127.0.0.1": {},
	"localhost": {},
	"0.0.0.0":   {},
	"::1":       {},
}

var (
	tzWords = []string{
		"Asia/Shanghai",
		"Asia/Hong_Kong",
		"Asia/Taipei",
		"Asia/Tokyo",
		"Asia/Singapore",
	}
	localeWords = []string{
		"zh-CN",
		"zh_CN",
		"zh-Hans",
	}
)

const (
	credentialPrefix   = `(?:[a-z0-9]+[-_])*`
	credentialSuffix   = `(?:password|passwd|pwd|secret|api_?key|secret_key|access_token)`
	compoundCredential = `(?:(?:proxy[-_]?)?authorization|(?:set[-_]?)?cookie|dsn|connection[-_]?string)`
	credentialURL      = `(?:database|redis|webhook|presigned)[-_]?url`
	credentialName     = `(?:` + credentialPrefix + `(?:` + compoundCredential + `|` + credentialURL + `|` +
		`ak|sk|access[-_]?key(?:[-_]?(?:id|secret))?|` +
		`(?:api|secret(?:[-_]?access)?|private|signing|encryption|master)[-_]?key|` +
		`(?:access|auth|session|refresh|id|security|sts|bot|service[-_]?account)[-_]?token|` +
		`session[-_]?id|kube[-_]?config|client[-_]?key[-_]?data)|signature|x[-_]?(?:amz|goog)[-_]?(?:signature|credential))`
	assignmentName   = `(?:` + credentialName + `|[a-z0-9_-]*` + credentialSuffix + `)`
	assignmentStart  = `(?:^|[^a-z0-9_?&-]|--)`
	assignmentSep    = `["']?[ \t]*[:=][ \t]*`
	headerPrefix     = `[ \t]*` + assignmentName + `[ \t]*:[ \t]*`
	doubleQuotedText = `((?:\\.|[^"\\\r\n])+)`
	quotedValue      = `"` + doubleQuotedText + `"|'((?:\\.|[^'\\\r\n])+)'`
	commandValue     = `(?:` + quotedValue + `|([^\s"';&|]+))`
)

var (
	rePEM = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]+-----[\s\S]*?-----END [A-Z0-9 ]+-----`)

	connectionSchemes = [...]string{
		"postgres", "postgresql", "mysql", "mariadb", "mongodb", "mongodb+srv",
		"redis", "rediss", "amqp", "amqps", "mssql", "sqlserver",
	}
	reConnectionTail = regexp.MustCompile(`^[^\s"'` + "`" + `<>]+`)

	reAPIKEY = regexp.MustCompile(`(?:sk-[A-Za-z0-9_-]{16,}|(?:AKIA|ASIA|CAK)[0-9A-Z]{16}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[baprs]-[A-Za-z0-9-]{10,}|AIza[0-9A-Za-z_-]{35}|glpat-[A-Za-z0-9_-]{20,}|hf_[A-Za-z0-9]{20,})`)
	reJWT    = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`)
	reBearer = regexp.MustCompile(`(?i)\bBearer\s+([A-Za-z0-9._~+/=-]{16,})`)

	reCredentialField      = regexp.MustCompile(`(?i)(?:^` + credentialName + `|` + credentialSuffix + `)$`)
	reCredentialAssignment = regexp.MustCompile(`(?i)(?:` + assignmentStart + assignmentName + assignmentSep + `|--` + assignmentName + `[ \t]+)` +
		`(?:` + quotedValue + `|([^\s"',;&{}\[\]][^\s"',;&{}]*))`)
	// NOTE: Shell single quotes are literal; only double quotes allow escaped delimiters.
	reQuotedHeader       = regexp.MustCompile(`(?i)'` + headerPrefix + `([^'\r\n]+)'|"` + headerPrefix + doubleQuotedText + `"`)
	reCompoundAssignment = regexp.MustCompile(`(?im)(?:^[ \t]*` + credentialPrefix + compoundCredential + assignmentSep + `([^\s"'{}\[\]][^\r\n]*)|` +
		assignmentStart + credentialPrefix + compoundCredential + assignmentSep + `([^\s"'{}\[\]][^"'\r\n{}]*))`)
	reCredentialURL     = regexp.MustCompile(`(?i)` + assignmentStart + credentialPrefix + credentialURL + assignmentSep + `([^\s"'{}\[\]]+)`)
	reQueryValue        = regexp.MustCompile(`[?&]([^\s?&#="'<>]+)=([^\s&#"'<>]+)`)
	reURLUser           = regexp.MustCompile(`(?i)\b(?:https?|git(?:\+https?)?|ssh)://([^\s/"'?#@]+)@`)
	reBasic             = regexp.MustCompile(`(?i)\bBasic[ \t]+([a-z0-9+/]+={0,2})`)
	reSSHKey            = regexp.MustCompile(`\b(?:ssh-(?:rsa|dss|ed25519)|ecdsa-sha2-nistp(?:256|384|521)|sk-(?:ssh-ed25519|ecdsa-sha2-nistp256)@openssh\.com)[ \t]+([A-Za-z0-9+/]{16,}={0,2})`)
	reCommandCredential = regexp.MustCompile(`(?:^|[\s/;|&])(?:curl[ \t]+(?:[^\s;|&]+[ \t]+)*?(?:-u[ \t]*|--user[= \t]+)|` +
		`redis-cli[ \t]+(?:[^\s;|&]+[ \t]+)*?(?:-a[ \t]*|--pass[= \t]+))` + commandValue)

	reIDCard  = regexp.MustCompile(`[1-9]\d{5}(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx]`)
	rePhone   = regexp.MustCompile(`1[3-9]\d{9}`)
	reIPv4    = regexp.MustCompile(`(?:(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.){3}(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)`)
	reIPv6    = regexp.MustCompile(`(?:[0-9a-fA-F]{1,4}:){7}[0-9a-fA-F]{1,4}|(?:[0-9a-fA-F]{1,4}:){1,7}:|(?:[0-9a-fA-F]{1,4}:){1,6}:[0-9a-fA-F]{1,4}|(?:[0-9a-fA-F]{1,4}:){1,5}(?::[0-9a-fA-F]{1,4}){1,2}|(?:[0-9a-fA-F]{1,4}:){1,4}(?::[0-9a-fA-F]{1,4}){1,3}|(?:[0-9a-fA-F]{1,4}:){1,3}(?::[0-9a-fA-F]{1,4}){1,4}|(?:[0-9a-fA-F]{1,4}:){1,2}(?::[0-9a-fA-F]{1,4}){1,5}|[0-9a-fA-F]{1,4}:(?::[0-9a-fA-F]{1,4}){1,6}|::(?:[0-9a-fA-F]{1,4}:){0,6}[0-9a-fA-F]{1,4}`)
	reLiteral = regexp.MustCompile(`\[~1P[A-Za-z0-9_-]{22,}\]`)
)

var credentialScanner = sync.OnceValues(func() (*scan.Scanner, error) {
	cfg, err := config.Default()
	if err != nil {
		return nil, err
	}
	// NOTE: Untrusted messages must not be able to suppress findings with source-code allow comments.
	return scan.New(cfg, scan.WithPrecompile(), scan.WithAllowSignatures())
})

type hit struct {
	start    int
	end      int
	priority int
	category string
}

// NOTE: Maskers are immutable and can be shared across concurrent requests in the same scope.
type Masker struct {
	aessiv *subtle.AESSIV
}

func NewMasker(root []byte, tokenID int) (*Masker, error) {
	if tokenID <= 0 {
		return nil, ErrInvalidTokenID
	}
	return newMasker(root, "token:"+strconv.Itoa(tokenID))
}

func NewPlaygroundMasker(root []byte, userID int) (*Masker, error) {
	if userID <= 0 {
		return nil, errors.New("datamasking: invalid playground user id")
	}
	return newMasker(root, "playground:user:"+strconv.Itoa(userID))
}

func newMasker(root []byte, scope string) (*Masker, error) {
	if len(root) != 32 {
		return nil, ErrInvalidRootKey
	}
	info := []byte("new-api:datamasking:v1:" + scope)
	salt := []byte("new-api-data-masking-salt-v1")
	r := hkdf.New(sha256.New, root, salt, info)
	derived := make([]byte, aesSIVKeySize)
	if _, err := io.ReadFull(r, derived); err != nil {
		return nil, fmt.Errorf("datamasking: key derivation failed: %w", err)
	}
	aessiv, err := subtle.NewAESSIV(derived)
	if err != nil {
		return nil, fmt.Errorf("datamasking: failed to init AES-SIV: %w", err)
	}
	return &Masker{aessiv: aessiv}, nil
}

func aadForCategory(cat string) []byte {
	return []byte("new-api:dm:v1:" + cat)
}

func (m *Masker) encryptSegment(cat string, plain string) (string, error) {
	var pt []byte
	if cat == catPHONE && len(plain) == 11 && isAllDigits(plain) {
		n, err := strconv.ParseUint(plain, 10, 64)
		if err != nil {
			return "", err
		}
		var buf [8]byte
		binary.BigEndian.PutUint64(buf[:], n)
		pt = buf[3:8]
	} else {
		pt = []byte(plain)
	}

	ct, err := m.aessiv.EncryptDeterministically(pt, aadForCategory(cat))
	if err != nil {
		return "", err
	}
	return TokenPrefix + base64.RawURLEncoding.EncodeToString(ct) + TokenSuffix, nil
}

func (m *Masker) decryptToken(tokenStr string) (string, bool) {
	if len(tokenStr) < minTokenLen || !strings.HasPrefix(tokenStr, TokenPrefix) || !strings.HasSuffix(tokenStr, TokenSuffix) {
		return "", false
	}
	encoded := tokenStr[len(TokenPrefix) : len(tokenStr)-len(TokenSuffix)]
	ct, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(ct) < aesSIVTagSize {
		return "", false
	}

	if len(ct) == aesSIVTagSize+5 {
		if pt, err := m.aessiv.DecryptDeterministically(ct, aadForCategory(catPHONE)); err == nil && len(pt) == 5 {
			var buf [8]byte
			copy(buf[3:8], pt)
			n := binary.BigEndian.Uint64(buf[:])
			if n >= 13000000000 && n <= 19999999999 {
				return strconv.FormatUint(n, 10), true
			}
		}
	}

	for _, cat := range restoreCategories {
		if pt, err := m.aessiv.DecryptDeterministically(ct, aadForCategory(cat)); err == nil {
			return string(pt), true
		}
	}
	return "", false
}

func IsCredentialField(name string) bool {
	return reCredentialField.MatchString(name)
}

func IsCredentialQueryParam(name string) bool {
	switch strings.ToLower(name) {
	case "key", "token", "sig":
		return true
	}
	return IsCredentialField(name)
}

func IsJSONContainer(text string) bool {
	trimmed := strings.TrimSpace(text)
	return len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') && gjson.Valid(text)
}

func VisitJSONStrings(root gjson.Result, visit func(name string, value gjson.Result) error) error {
	var walk func(string, gjson.Result, int) error
	walk = func(name string, v gjson.Result, depth int) error {
		if depth > MaxJSONDepth {
			return fmt.Errorf("JSON nesting depth exceeds limit (%d)", MaxJSONDepth)
		}
		switch v.Type {
		case gjson.String:
			return visit(name, v)
		case gjson.JSON:
			var err error
			// NOTE: Names inside a credential object, such as kubeconfig, can be arbitrary.
			credential := IsCredentialField(name)
			v.ForEach(func(key, child gjson.Result) bool {
				field := name
				if !credential && key.Type == gjson.String {
					field = key.String()
				}
				err = walk(field, child, depth+1)
				return err == nil
			})
			return err
		}
		return nil
	}
	return walk("", root, 0)
}

func (m *Masker) MaskText(text string) (string, bool, error) {
	return m.MaskField("", text)
}

func (m *Masker) MaskField(name, text string) (string, bool, error) {
	if text == "" {
		return text, false, nil
	}
	if name != "" && IsCredentialField(name) {
		masked, err := m.encryptSegment(catPASSWORD, text)
		return masked, err == nil, err
	}
	hits, err := findAllHits(name, text)
	if err != nil {
		return "", false, err
	}
	if len(hits) == 0 {
		return text, false, nil
	}

	var b strings.Builder
	b.Grow(len(text) + len(hits)*24)
	cursor := 0
	for _, h := range hits {
		if h.start < cursor {
			continue
		}
		b.WriteString(text[cursor:h.start])
		tok, err := m.encryptSegment(h.category, text[h.start:h.end])
		if err != nil {
			return "", false, err
		}
		b.WriteString(tok)
		cursor = h.end
	}
	b.WriteString(text[cursor:])
	return b.String(), true, nil
}

func (m *Masker) RestoreText(text string) (string, bool) {
	if text == "" || !strings.Contains(text, TokenPrefix) {
		return text, false
	}

	var b strings.Builder
	cursor := 0
	changed := false
	for cursor < len(text) {
		idx := strings.Index(text[cursor:], TokenPrefix)
		if idx < 0 {
			break
		}
		start := cursor + idx
		endRel := strings.IndexByte(text[start+len(TokenPrefix):], ']')
		if endRel < 0 {
			break
		}
		end := start + len(TokenPrefix) + endRel + 1
		candidate := text[start:end]
		if plain, ok := m.decryptToken(candidate); ok {
			if !changed {
				b.Grow(len(text))
				changed = true
			}
			b.WriteString(text[cursor:start])
			b.WriteString(plain)
			cursor = end
			continue
		}
		// Advance past TokenPrefix so nested/adjacent prefixes are still scanned.
		if changed {
			b.WriteString(text[cursor : start+len(TokenPrefix)])
		}
		cursor = start + len(TokenPrefix)
	}
	if !changed {
		return text, false
	}
	b.WriteString(text[cursor:])
	return b.String(), true
}

// TrailingPrefixStart returns the byte index of a trailing incomplete TokenPrefix
// (or partial prefix `[`, `[~`, `[~1`) at the end of s, or -1 if none.
func TrailingPrefixStart(s string) int {
	if s == "" {
		return -1
	}
	// Check complete "[~1P" without a closing "]" after it.
	if idx := strings.LastIndex(s, TokenPrefix); idx >= 0 {
		if strings.IndexByte(s[idx+len(TokenPrefix):], ']') < 0 {
			return idx
		}
	}
	// Check partial prefix at very end: "[~1", "[~", "["
	for _, partial := range []string{"[~1", "[~", "["} {
		if strings.HasSuffix(s, partial) {
			return len(s) - len(partial)
		}
	}
	return -1
}

func betterleaksHits(name, text string) ([]hit, error) {
	scanner, err := credentialScanner()
	if err != nil {
		return nil, fmt.Errorf("datamasking: initialize Betterleaks: %w", err)
	}
	// NOTE: Generic rules need the field name, but only the value may be rewritten.
	raw := text
	if name != "" {
		raw = name + " = " + text
	}
	offset := len(raw) - len(text)
	spans, err := scanner.ScanSpans(context.Background(), sources.Fragment{Raw: raw})
	if err != nil {
		return nil, errors.New("datamasking: Betterleaks scan failed")
	}
	candidates := make([]hit, 0, len(spans))
	for _, span := range spans {
		if span.End <= offset {
			continue
		}
		span.Start = max(0, span.Start-offset)
		span.End -= offset
		// NOTE: Some rules include the surrounding shell quotes in their capture.
		value := text[span.Start:span.End]
		if len(value) > 2 && (value[0] == '\'' || value[0] == '"') && value[0] == value[len(value)-1] {
			span.Start++
			span.End--
		}
		candidates = append(candidates, hit{start: span.Start, end: span.End, category: catAPIKEY})
	}
	return candidates, nil
}

func firstCredentialOffset(line string, nonCredentials map[string]struct{}) int {
	// NOTE: CLI flags and the two non-ASCII folds of [a-z] need the full expression.
	if strings.Contains(line, "--") || strings.Contains(line, "ſ") || strings.Contains(line, "K") {
		return 0
	}
	for pos := 0; pos < len(line); {
		i := strings.IndexAny(line[pos:], ":=")
		if i < 0 {
			break
		}
		end := pos + i
		pos = end + 1
		for end > 0 && (line[end-1] == ' ' || line[end-1] == '\t') {
			end--
		}
		if end > 0 && (line[end-1] == '\'' || line[end-1] == '"') {
			end--
		}
		start := end
		for start > 0 && isIdentChar(line[start-1]) {
			start--
		}
		name := line[start:end]
		if _, known := nonCredentials[name]; known || name == "" {
			continue
		}
		if IsCredentialField(name) {
			// NOTE: Retain indentation so a mid-line header never looks like a line-start header.
			for start > 0 && (line[start-1] == ' ' || line[start-1] == '\t') {
				start--
			}
			return start
		}
		// NOTE: Bound the per-scan cache even for logs with unique field names.
		if len(nonCredentials) < 64 {
			nonCredentials[name] = struct{}{}
		}
	}
	return -1
}

func scanRuns(text string, accepts func(byte) bool, visit func(int, int)) {
	for i := 0; i < len(text); {
		if !accepts(text[i]) {
			i++
			continue
		}
		start := i
		i++
		for i < len(text) && accepts(text[i]) {
			i++
		}
		visit(start, i)
	}
}

func scanConnectionStrings(text string, visit func(int, int)) {
	for offset := 0; offset < len(text); {
		i := strings.Index(text[offset:], "://")
		if i < 0 {
			return
		}
		prefix := text[offset : offset+i]
		offset += i + len("://")
		for _, scheme := range connectionSchemes {
			if !strings.HasSuffix(prefix, scheme) {
				continue
			}
			if value := reConnectionTail.FindString(text[offset:]); value != "" {
				visit(offset-len("://")-len(scheme), offset+len(value))
				offset += len(value)
			}
			break
		}
	}
}

func findAllHits(name, text string) ([]hit, error) {
	candidates, err := betterleaksHits(name, text)
	if err != nil {
		return nil, err
	}
	addHit := func(start, end, priority int, cat string) {
		candidates = append(candidates, hit{start: start, end: end, priority: priority, category: cat})
	}
	if IsJSONContainer(text) {
		// NOTE: Keep the raw escapes and merge these spans with ordinary text detections.
		err := VisitJSONStrings(gjson.Parse(text), func(field string, value gjson.Result) error {
			if value.Str != "" && IsCredentialField(field) {
				addHit(value.Index+1, value.Index+len(value.Raw)-1, 104, catPASSWORD)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	for _, loc := range reLiteral.FindAllStringIndex(text, -1) {
		enc := text[loc[0]+len(TokenPrefix) : loc[1]-len(TokenSuffix)]
		if raw, err := base64.RawURLEncoding.DecodeString(enc); err == nil && len(raw) >= aesSIVTagSize {
			addHit(loc[0], loc[1], 130, catLITERAL)
		}
	}

	addCaptures := func(re *regexp.Regexp, priority int, cat string, start, end int) {
		for _, sub := range re.FindAllStringSubmatchIndex(text[start:end], -1) {
			// NOTE: Quoted and unquoted credentials use separate capture groups.
			i := 2
			for sub[i] < 0 {
				i += 2
			}
			addHit(start+sub[i], start+sub[i+1], priority, cat)
		}
	}

	addDictHits := func(words []string, priority int, cat string) {
		for _, w := range words {
			offset := 0
			for offset < len(text) {
				idx := strings.Index(text[offset:], w)
				if idx < 0 {
					break
				}
				s := offset + idx
				e := s + len(w)
				if isWordBoundary(text, s, e) {
					if _, skip := defaultAllowlist[w]; !skip {
						addHit(s, e, priority, cat)
					}
				}
				offset = e
			}
		}
	}

	if strings.ContainsAny(text, ":=") || strings.Contains(text, "--") {
		nonCredentials := make(map[string]struct{})
		start := 0
		for line := range strings.Lines(text) {
			end := start + len(line)
			if offset := firstCredentialOffset(line, nonCredentials); offset >= 0 {
				// NOTE: assignmentStart consumes the byte preceding the key, including a newline.
				from := max(0, start+offset-1)
				if strings.ContainsAny(line, `"'`) {
					addCaptures(reQuotedHeader, 125, catPASSWORD, from, end)
				}
				addCaptures(reCompoundAssignment, 124, catPASSWORD, from, end)
				addCaptures(reCredentialURL, 123, catPASSWORD, from, end)
				addCaptures(reCredentialAssignment, 104, catPASSWORD, from, end)
			}
			start = end
		}
	}
	if strings.Contains(text, "curl") || strings.Contains(text, "redis-cli") {
		addCaptures(reCommandCredential, 122, catPASSWORD, 0, len(text))
	}
	for _, loc := range rePEM.FindAllStringIndex(text, -1) {
		addHit(loc[0], loc[1], 120, catPEM)
	}
	addDictHits(tzWords, 115, catTZ)
	addDictHits(localeWords, 110, catLOCALE)
	scanConnectionStrings(text, func(s, e int) { addHit(s, e, 105, catCONNSTR) })
	if strings.Contains(text, "@") && strings.Contains(text, "://") {
		addCaptures(reURLUser, 103, catPASSWORD, 0, len(text))
	}
	if strings.ContainsAny(text, "?&") {
		for _, match := range reQueryValue.FindAllStringSubmatchIndex(text, -1) {
			name, err := url.QueryUnescape(text[match[2]:match[3]])
			if err == nil && IsCredentialQueryParam(name) {
				addHit(match[4], match[5], 105, catPASSWORD)
			}
		}
	}
	for _, loc := range reJWT.FindAllStringIndex(text, -1) {
		s, e := loc[0], loc[1]
		if (s == 0 || !isIdentChar(text[s-1])) && (e == len(text) || !isIdentChar(text[e])) {
			addHit(s, e, 95, catTOKEN)
		}
	}
	if strings.Contains(text, "ssh-") || strings.Contains(text, "ecdsa-") {
		addCaptures(reSSHKey, 102, catPEM, 0, len(text))
	}
	if strings.ContainsAny(text, "bB") {
		for _, match := range reBasic.FindAllStringSubmatchIndex(text, -1) {
			s, e := match[2], match[3]
			decoded, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(text[s:e], "="))
			if err == nil && strings.Contains(string(decoded), ":") {
				addHit(s, e, 95, catTOKEN)
			}
		}
		addCaptures(reBearer, 95, catTOKEN, 0, len(text))
	}

	scanBoundedTokens(text, addHit)
	return mergeHits(candidates), nil
}

func scanBoundedTokens(text string, addHit func(start, end, priority int, cat string)) {
	// NOTE: A partial match inside a longer run would fail the boundary checks.
	addWhole := func(re *regexp.Regexp, s, e, priority int, cat string) {
		if loc := re.FindStringIndex(text[s:e]); loc != nil && loc[0] == 0 && loc[1] == e-s {
			if _, skip := defaultAllowlist[text[s:e]]; !skip {
				addHit(s, e, priority, cat)
			}
		}
	}
	scanRuns(text, isIdentChar, func(s, e int) {
		// NOTE: Slack's five-byte prefix plus ten characters is the shortest local API key.
		if e-s >= 15 {
			addWhole(reAPIKEY, s, e, 100, catAPIKEY)
		}
	})
	scanRuns(text, isDigit, func(s, e int) {
		switch e - s {
		case 11:
			if rePhone.MatchString(text[s:e]) {
				addHit(s, e, 82, catPHONE)
			}
		case 17, 18:
			end := s + 18
			if end <= len(text) && (end == len(text) || !isDigit(text[end])) && reIDCard.MatchString(text[s:end]) {
				addHit(s, end, 85, catIDCARD)
			}
		}
	})
	if strings.Contains(text, ".") {
		scanRuns(text, func(b byte) bool { return isDigit(b) || b == '.' }, func(s, e int) {
			if e-s >= 7 && e-s <= 15 && strings.Count(text[s:e], ".") == 3 {
				addWhole(reIPv4, s, e, 70, catIP)
			}
		})
	}
	if strings.Contains(text, ":") {
		scanRuns(text, isHexOrColon, func(s, e int) {
			if e-s >= 3 && e-s <= 39 && (strings.Contains(text[s:e], "::") || strings.Count(text[s:e], ":") == 7) {
				addWhole(reIPv6, s, e, 70, catIP)
			}
		})
	}
}

func mergeHits(candidates []hit) []hit {
	if len(candidates) == 0 {
		return nil
	}

	// NOTE: A query token inside a webhook URL must not leave the URL's secret path exposed.
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.start != b.start {
			return a.start < b.start
		}
		if a.end != b.end {
			return a.end > b.end
		}
		return a.priority > b.priority
	})
	accepted := candidates[:1]
	for _, cand := range candidates[1:] {
		last := &accepted[len(accepted)-1]
		if cand.start >= last.end {
			accepted = append(accepted, cand)
		} else if cand.end > last.end {
			last.end = cand.end
			last.category = catLITERAL
		}
	}
	return accepted
}

func isAllDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
}

func isHexOrColon(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F') || b == ':'
}

func isWordBoundary(text string, start, end int) bool {
	if start > 0 {
		r := rune(text[start-1])
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '/' {
			return false
		}
	}
	if end < len(text) {
		r := rune(text[end])
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '/' {
			return false
		}
	}
	return true
}
