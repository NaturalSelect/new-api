package datamasking

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/tink-crypto/tink-go/v2/daead/subtle"
	"golang.org/x/crypto/hkdf"
)

const (
	TokenPrefix = "[~1P"
	TokenSuffix = "]"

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

var (
	rePEM      = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]+-----[\s\S]*?-----END [A-Z0-9 ]+-----`)
	reCONNSTR  = regexp.MustCompile(`(?:postgres(?:ql)?|mysql|mariadb|mongodb(?:\+srv)?|rediss?|amqps?|mssql|sqlserver)://[^\s"'` + "`" + `<>]+`)
	reAPIKEY   = regexp.MustCompile(`(?:sk-[A-Za-z0-9_-]{16,}|(?:AKIA|ASIA)[0-9A-Z]{16}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[baprs]-[A-Za-z0-9-]{10,}|AIza[0-9A-Za-z_-]{35}|glpat-[A-Za-z0-9_-]{20,}|hf_[A-Za-z0-9]{20,})`)
	reJWT      = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`)
	reBearer   = regexp.MustCompile(`(?i)\bBearer\s+([A-Za-z0-9._~+/=-]{16,})`)
	rePassword = regexp.MustCompile(`(?i)(?:password|passwd|pwd|secret|api_key|apikey|access_token|secret_key)["']?\s*[:=]\s*["']?([^\s"',;\n\r}{]{6,})["']?`)
	reIDCard   = regexp.MustCompile(`[1-9]\d{5}(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx]`)
	rePhone    = regexp.MustCompile(`1[3-9]\d{9}`)
	reIPv4     = regexp.MustCompile(`(?:(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.){3}(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)`)
	reIPv6     = regexp.MustCompile(`(?:[0-9a-fA-F]{1,4}:){7}[0-9a-fA-F]{1,4}|(?:[0-9a-fA-F]{1,4}:){1,7}:|(?:[0-9a-fA-F]{1,4}:){1,6}:[0-9a-fA-F]{1,4}|(?:[0-9a-fA-F]{1,4}:){1,5}(?::[0-9a-fA-F]{1,4}){1,2}|(?:[0-9a-fA-F]{1,4}:){1,4}(?::[0-9a-fA-F]{1,4}){1,3}|(?:[0-9a-fA-F]{1,4}:){1,3}(?::[0-9a-fA-F]{1,4}){1,4}|(?:[0-9a-fA-F]{1,4}:){1,2}(?::[0-9a-fA-F]{1,4}){1,5}|[0-9a-fA-F]{1,4}:(?::[0-9a-fA-F]{1,4}){1,6}|::(?:[0-9a-fA-F]{1,4}:){0,6}[0-9a-fA-F]{1,4}`)
	reLiteral  = regexp.MustCompile(`\[~1P[A-Za-z0-9_-]{22,}\]`)
)

type hit struct {
	start    int
	end      int
	priority int
	category string
	isLit    bool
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

func (m *Masker) MaskText(text string) (string, bool, error) {
	if text == "" {
		return text, false, nil
	}
	hits := findAllHits(text)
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

func findAllHits(text string) []hit {
	var candidates []hit

	for _, loc := range reLiteral.FindAllStringIndex(text, -1) {
		enc := text[loc[0]+len(TokenPrefix) : loc[1]-len(TokenSuffix)]
		if raw, err := base64.RawURLEncoding.DecodeString(enc); err == nil && len(raw) >= aesSIVTagSize {
			candidates = append(candidates, hit{start: loc[0], end: loc[1], priority: 130, category: catLITERAL, isLit: true})
		}
	}

	addRegexHits := func(re *regexp.Regexp, priority int, cat string, group int, boundary func(start, end int) bool) {
		if group == 0 {
			for _, loc := range re.FindAllStringIndex(text, -1) {
				if boundary != nil && !boundary(loc[0], loc[1]) {
					continue
				}
				seg := text[loc[0]:loc[1]]
				if _, skip := defaultAllowlist[seg]; skip {
					continue
				}
				candidates = append(candidates, hit{start: loc[0], end: loc[1], priority: priority, category: cat})
			}
			return
		}
		for _, sub := range re.FindAllStringSubmatchIndex(text, -1) {
			if len(sub) <= group*2+1 || sub[group*2] < 0 {
				continue
			}
			s, e := sub[group*2], sub[group*2+1]
			if boundary != nil && !boundary(s, e) {
				continue
			}
			seg := text[s:e]
			if _, skip := defaultAllowlist[seg]; skip {
				continue
			}
			candidates = append(candidates, hit{start: s, end: e, priority: priority, category: cat})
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
						candidates = append(candidates, hit{start: s, end: e, priority: priority, category: cat})
					}
				}
				offset = e
			}
		}
	}

	addRegexHits(rePEM, 120, catPEM, 0, nil)
	addDictHits(tzWords, 115, catTZ)
	addDictHits(localeWords, 110, catLOCALE)
	addRegexHits(reCONNSTR, 105, catCONNSTR, 0, nil)
	addRegexHits(reAPIKEY, 100, catAPIKEY, 0, func(s, e int) bool {
		return (s == 0 || !isIdentChar(text[s-1])) && (e == len(text) || !isIdentChar(text[e]))
	})
	addRegexHits(reJWT, 95, catTOKEN, 0, func(s, e int) bool {
		return (s == 0 || !isIdentChar(text[s-1])) && (e == len(text) || !isIdentChar(text[e]))
	})
	addRegexHits(reBearer, 95, catTOKEN, 1, nil)
	addRegexHits(rePassword, 90, catPASSWORD, 1, nil)
	addRegexHits(reIDCard, 85, catIDCARD, 0, func(s, e int) bool {
		return (s == 0 || !isDigit(text[s-1])) && (e == len(text) || !isDigit(text[e]))
	})
	addRegexHits(rePhone, 82, catPHONE, 0, func(s, e int) bool {
		return (s == 0 || !isDigit(text[s-1])) && (e == len(text) || !isDigit(text[e]))
	})
	addRegexHits(reIPv4, 70, catIP, 0, func(s, e int) bool {
		if s > 0 && (isDigit(text[s-1]) || text[s-1] == '.') {
			return false
		}
		if e < len(text) && (isDigit(text[e]) || text[e] == '.') {
			return false
		}
		return true
	})
	addRegexHits(reIPv6, 70, catIP, 0, func(s, e int) bool {
		if s > 0 && (isHexOrColon(text[s-1])) {
			return false
		}
		if e < len(text) && (isHexOrColon(text[e])) {
			return false
		}
		return true
	})

	if len(candidates) == 0 {
		return nil
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].priority != candidates[j].priority {
			return candidates[i].priority > candidates[j].priority
		}
		if candidates[i].start != candidates[j].start {
			return candidates[i].start < candidates[j].start
		}
		return candidates[i].end > candidates[j].end
	})

	var accepted []hit
	for _, cand := range candidates {
		overlaps := false
		for idx := range accepted {
			a := &accepted[idx]
			if cand.start < a.end && cand.end > a.start {
				if cand.isLit || a.isLit {
					if cand.start < a.start {
						a.start = cand.start
					}
					if cand.end > a.end {
						a.end = cand.end
					}
					a.isLit = true
				}
				overlaps = true
				break
			}
		}
		if !overlaps {
			accepted = append(accepted, cand)
		}
	}

	sort.Slice(accepted, func(i, j int) bool {
		return accepted[i].start < accepted[j].start
	})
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
