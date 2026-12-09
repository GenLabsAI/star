package memory

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode"
)

// Memory is written to a plaintext file and read into every future
// prompt, so a credential in a note would leak to every provider call and
// sit in the repository. The guard below is deliberately narrow: it
// refuses a value with the shape of a credential, and leaves a note that
// only says where the credential lives alone.
//
// It is not a secret scanner. A credential pasted in a shape none of
// these rules recognise (an opaque value the note calls "the password"
// with no key-shaped assignment) still gets through. See the report for
// the limits.

// SecretKind is the shape of credential found in a note body. It is
// reported instead of the value, so a refusal never repeats the secret.
type SecretKind string

const (
	// SecretProviderKey is a key with a known provider prefix, such as
	// sk-live-, ghp_ or AKIA.
	SecretProviderKey SecretKind = "provider API key"
	// SecretBearerToken is a value sent as an HTTP bearer token.
	SecretBearerToken SecretKind = "bearer token"
	// SecretAssignment is a key/secret/token/password assignment with a
	// value that looks like a credential.
	SecretAssignment SecretKind = "secret assignment"
	// SecretPrivateKey is a PEM private key block.
	SecretPrivateKey SecretKind = "private key block"
	// SecretConnString is a connection string with an embedded password.
	SecretConnString SecretKind = "connection string password"
	// SecretEntropy is an opaque high-entropy blob in a key-shaped
	// context.
	SecretEntropy SecretKind = "high-entropy key"
)

// ErrSecret is the sentinel behind a [SecretError], for errors.Is.
var ErrSecret = errors.New("note looked like it carried a live credential")

// SecretError is the refusal returned when a body carries a credential.
// It names the shape, never the value.
type SecretError struct {
	Kind SecretKind
}

func (e *SecretError) Error() string {
	return fmt.Sprintf(
		"Refused: the note contains what looks like a %s, so nothing was stored. Memory is a plaintext file that is read into every future prompt. Save where the credential lives instead (for example \"the staging key is in 1Password\"), never the value itself.",
		e.Kind,
	)
}

// Is lets errors.Is(err, ErrSecret) match a refusal.
func (e *SecretError) Is(target error) bool { return target == ErrSecret }

// secretPatterns are unambiguous shapes: a provider key or a private key
// header is a credential whatever the note says about it.
var secretPatterns = []struct {
	kind SecretKind
	re   *regexp.Regexp
}{
	{SecretPrivateKey, regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)},
	{SecretProviderKey, regexp.MustCompile(`\b(?:sk|rk|pk)[-_](?:live|test|proj|ant|or)[-_][A-Za-z0-9][A-Za-z0-9_-]{5,}`)},
	{SecretProviderKey, regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}`)},
	{SecretProviderKey, regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}`)},
	{SecretProviderKey, regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`)},
	{SecretProviderKey, regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`)},
	{SecretProviderKey, regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
	{SecretProviderKey, regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}`)},
	{SecretProviderKey, regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{16,}`)},
	{SecretProviderKey, regexp.MustCompile(`\bnpm_[A-Za-z0-9]{20,}`)},
	{SecretProviderKey, regexp.MustCompile(`\bpypi-[A-Za-z0-9_-]{20,}`)},
	{SecretBearerToken, regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9\-._~+/]{20,}={0,2}`)},
}

// secretAssignment matches KEY=value and token: value where the name says
// the value is a credential. The value is checked separately, so
// DEPLOY_KEY=$DEPLOY_KEY and TOKEN=<your token> are not refused.
var secretAssignment = regexp.MustCompile(`(?i)\b([A-Za-z_][A-Za-z0-9_]*(?:KEY|SECRET|TOKEN|PASSWORD|PASSWD|PWD|CREDENTIAL|APIKEY|AUTH)[A-Za-z0-9_]*)\s*[:=]\s*([^\s"'` + "`" + `,;)]{8,})`)

// connString matches a URL whose userinfo carries a password.
var connString = regexp.MustCompile(`(?i)\b(?:postgres(?:ql)?|mysql|mongodb(?:\+srv)?|redis|rediss|amqp|amqps|mssql|sqlserver|clickhouse)://[^\s/@:]+:([^\s/@]+)@`)

// keyContext marks a line as talking about a credential, which is what
// makes an opaque blob suspicious rather than just a long identifier.
var keyContext = regexp.MustCompile(`(?i)\b(?:api[_-]?key|apikey|token|secret|password|passwd|credential|auth)\b`)

// hashContext marks a line as a checksum, where a long hex string is
// expected and is not a credential.
var hashContext = regexp.MustCompile(`(?i)\b(?:sha(?:1|224|256|384|512)?|commit|hash|digest|checksum|revision)\b`)

// blob matches a candidate opaque token.
var blob = regexp.MustCompile(`[A-Za-z0-9+/=_-]{24,}`)

// referenceWords are values that point at a credential rather than carry
// one. A note saying a key lives in one of these must survive.
var referenceWords = []string{
	"1password", "onepassword", "vault", "keychain", "keyring",
	"bitwarden", "lastpass", "dashlane", "sops", "secretsmanager",
	"secretmanager", "redacted", "changeme", "placeholder", "example",
	"your-", "your_", "xxx", "***", "...",
}

// DetectSecret reports the shape of credential a note body carries. It
// never returns the value, so a caller can report the refusal safely.
func DetectSecret(body string) (SecretKind, bool) {
	for _, pattern := range secretPatterns {
		if pattern.re.MatchString(body) {
			return pattern.kind, true
		}
	}
	for _, match := range secretAssignment.FindAllStringSubmatch(body, -1) {
		if looksLikeCredential(match[2]) {
			return SecretAssignment, true
		}
	}
	for _, match := range connString.FindAllStringSubmatch(body, -1) {
		if looksLikeCredential(match[1]) {
			return SecretConnString, true
		}
	}
	if highEntropySecret(body) {
		return SecretEntropy, true
	}
	return "", false
}

// looksLikeCredential separates a value from a pointer. A variable, a
// placeholder, a vault reference or a bare word is not a credential.
func looksLikeCredential(value string) bool {
	v := strings.Trim(value, `"'`+"`")
	if v == "" {
		return false
	}
	if strings.HasPrefix(v, "$") || strings.HasPrefix(v, "%") ||
		strings.HasPrefix(v, "<") || strings.HasPrefix(v, "{{") {
		return false
	}
	lower := strings.ToLower(v)
	for _, word := range referenceWords {
		if strings.Contains(lower, word) {
			return false
		}
	}
	// A path names a location, not a secret. A base64 value can contain
	// a slash, so only reject values that are clearly paths.
	if strings.HasPrefix(v, "/") || strings.HasPrefix(v, "./") ||
		strings.HasPrefix(v, "../") || strings.Contains(v, "://") {
		return false
	}
	// A bare word with no digit or punctuation is prose, not a value.
	if !hasDigit(v) && !hasSymbol(v) && len(v) < 24 {
		return false
	}
	return true
}

// highEntropySecret finds an opaque value near a key-shaped word. The
// context requirement is what keeps git hashes and opaque identifiers out
// of the guard.
func highEntropySecret(body string) bool {
	for _, line := range strings.Split(body, "\n") {
		if !keyContext.MatchString(line) {
			continue
		}
		hashy := hashContext.MatchString(line)
		for _, word := range blob.FindAllString(line, -1) {
			if !hasLetter(word) || !hasDigit(word) {
				continue
			}
			if hashy && isHex(word) {
				continue
			}
			if entropy(word) >= 4.0 {
				return true
			}
		}
	}
	return false
}

func hasDigit(s string) bool {
	for _, r := range s {
		if unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

func hasLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

func hasSymbol(s string) bool {
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

func isHex(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

// entropy is Shannon entropy in bits per character. A random base64 or
// mixed-case token sits above four; a word or a slug does not.
func entropy(s string) float64 {
	if s == "" {
		return 0
	}
	counts := map[rune]int{}
	for _, r := range s {
		counts[r]++
	}
	total := float64(len([]rune(s)))
	var bits float64
	for _, count := range counts {
		p := float64(count) / total
		bits -= p * math.Log2(p)
	}
	return bits
}

// narrationVerbs open a note that reports what the turn did. They are
// past-tense on purpose: "Run the migrations first" is an instruction,
// "Ran the migrations" is a report.
var narrationVerbs = map[string]bool{
	"added": true, "applied": true, "attempted": true, "bumped": true,
	"built": true, "changed": true, "checked": true, "cleaned": true,
	"committed": true, "corrected": true, "created": true, "deleted": true,
	"disabled": true, "documented": true, "edited": true, "enabled": true,
	"executed": true, "extracted": true, "fixed": true, "formatted": true,
	"generated": true, "installed": true, "introduced": true,
	"investigated": true, "looked": true, "merged": true, "migrated": true,
	"moved": true, "patched": true, "pushed": true, "ran": true,
	"refactored": true, "regenerated": true, "removed": true,
	"renamed": true, "replaced": true, "restored": true, "reviewed": true,
	"reverted": true, "simplified": true, "split": true, "started": true,
	"stopped": true, "switched": true, "tested": true, "tightened": true,
	"tried": true, "trimmed": true, "updated": true, "upgraded": true,
	"verified": true, "wired": true, "wrote": true,
}

var (
	// narrFirstPerson is the agent talking about itself.
	narrFirstPerson = regexp.MustCompile(`(?i)\b(?:I|we)\s+(?:then\s+|also\s+|just\s+|already\s+)?(?:ran|run|fixed|added|removed|renamed|changed|updated|created|deleted|moved|started|stopped|checked|verified|installed|wrote|edited|refactored|tested|built|committed|pushed|patched|tweaked|corrected|switched|set|tried|looked|found|noticed|saw|confirmed)\b`)
	// narrStatus is the classic progress report.
	narrStatus = regexp.MustCompile(`(?i)\b(?:the\s+|all\s+)?(?:tests?|build|suite|linter|checks?|ci)\s+(?:now\s+)?(?:pass(?:es|ed)?|succeed(?:s|ed)?|is\s+green|went\s+green|is\s+clean)\b|\ball\s+tests\s+(?:pass|passed)\b|\bno\s+errors\b|\bthis\s+(?:turn|session)\b|\bwhile\s+investigating\b|\bin\s+this\s+session\b`)
	// durableMarker is a word that makes a note about the project rather
	// than about the turn. Its presence vetoes the narration filter, so
	// the filter errs towards keeping a fact.
	durableMarker = regexp.MustCompile(`(?i)\b(?:must|needs?|required?|should|cannot|can't|never|always|because|otherwise|only|so\s+that|fails?|breaks?|unless|instead|defaults?)\b`)
)

// IsNarration reports whether a note narrates the turn's actions instead
// of stating a fact about the project. The reason is safe to log.
//
// A note survives when it carries a durable marker ("needs", "because",
// "never"), even if it also describes an action: "I found that CI needs
// -count=1" is knowledge, and losing it would cost more than the
// narration it resembles.
func IsNarration(body string) (bool, string) {
	text := strings.TrimSpace(body)
	if text == "" {
		return false, ""
	}
	if durableMarker.MatchString(text) {
		return false, ""
	}
	if narrFirstPerson.MatchString(text) {
		return true, "reports what the agent did"
	}
	if narrStatus.MatchString(text) {
		return true, "reports the turn's status"
	}
	first := firstNoteLine(text)
	first = strings.TrimLeft(first, "#>*-+ \t")
	if narrationVerbs[firstWord(strings.ToLower(strings.TrimSpace(first)))] {
		return true, "opens with what the agent did"
	}
	return false, ""
}

// firstNoteLine is the note's first non-empty line, which is the line
// that says what the note is about.
func firstNoteLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			return line
		}
	}
	return ""
}

// firstWord returns the leading run of letters, so markdown punctuation
// does not hide the verb.
func firstWord(s string) string {
	for i, r := range s {
		if !unicode.IsLetter(r) && r != '\'' {
			return s[:i]
		}
	}
	return s
}
