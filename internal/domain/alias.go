package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// ExternalBRLAccountAlias is the single external counterpart for every bank inflow/outflow.
// Midaz creates it automatically and forbids creating any other "@external/" account, so the
// plugin never provisions it. The origin of a movement is identified by transaction metadata
// ("origin", "provider"), not by a dedicated external account.
const ExternalBRLAccountAlias = "@external/BRL"

// NormalizeAccountAlias makes an internal account alias Midaz-safe (^[a-zA-Z0-9@:_-]+$) by
// replacing "/" with "_" (e.g. "@merchant_alpha/of_sicredi" -> "@merchant_alpha_of_sicredi").
// Hierarchy is expressed via parentAccountId, never via "/".
func NormalizeAccountAlias(raw string) string {
	return strings.ReplaceAll(strings.TrimSpace(raw), "/", "_")
}

// Midaz v3 alias rules (pkg/constant AccountAliasAcceptedChars and the
// prohibitedexternalaccountprefix validator): only a-zA-Z0-9@:_- and never "@external".
var aliasAcceptedChars = regexp.MustCompile(`^[a-zA-Z0-9@:_-]+$`)

const (
	aliasMaxLength        = 100
	externalAccountPrefix = "@external"
)

var nonSlugChars = regexp.MustCompile(`[^a-z0-9]+`)

// Slugify turns free text into an alias fragment: lowercase, no accents, words joined by "_".
func Slugify(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	plain, _, err := transform.String(t, s)
	if err != nil {
		plain = s
	}
	plain = strings.ToLower(plain)
	plain = nonSlugChars.ReplaceAllString(plain, "_")
	return strings.Trim(plain, "_")
}

// NormalizeAlias adds the leading "@" when missing and checks the alias against Midaz rules.
// "/" is refused: Midaz rejects it in aliases, so hierarchy is expressed with "_" (e.g. @merchant_alpha_of_sicredi).
func NormalizeAlias(alias string) (string, error) {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return "", errors.New("alias is empty")
	}
	if !strings.HasPrefix(alias, "@") {
		alias = "@" + alias
	}
	if len(alias) < 2 {
		return "", errors.New("alias is empty")
	}
	if strings.Contains(alias, "/") {
		return "", fmt.Errorf("alias %q cannot contain \"/\"; use \"_\" instead", alias)
	}
	if !aliasAcceptedChars.MatchString(alias) {
		return "", fmt.Errorf("alias %q has invalid characters; only letters, digits, @ : _ - are accepted", alias)
	}
	if strings.Contains(strings.ToLower(alias), externalAccountPrefix) {
		return "", fmt.Errorf("alias %q cannot contain %q", alias, externalAccountPrefix)
	}
	if len(alias) > aliasMaxLength {
		return "", fmt.Errorf("alias %q is longer than %d characters", alias, aliasMaxLength)
	}
	return alias, nil
}
