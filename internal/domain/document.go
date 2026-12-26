package domain

import (
	"errors"
	"strings"
)

// CompanyDocument returns a CNPJ without punctuation, or "" for anything else. CPFs are dropped on
// purpose: the reconciler only needs to recognise companies, and a person's document is not kept.
// Letters are accepted because new CNPJs are alphanumeric.
func CompanyDocument(raw string) string {
	doc := strings.Map(func(r rune) rune {
		switch {
		case r >= '0' && r <= '9', r >= 'A' && r <= 'Z':
			return r
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		}
		return -1
	}, raw)
	if len(doc) != 14 {
		return ""
	}
	return doc
}

// NormalizeCNPJ keeps only digits and validates the CNPJ check digits.
func NormalizeCNPJ(raw string) (string, error) {
	var b strings.Builder
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	d := b.String()
	if len(d) != 14 {
		return "", errors.New("CNPJ must have 14 digits")
	}
	if strings.Count(d, d[:1]) == 14 {
		return "", errors.New("CNPJ is invalid")
	}

	digit := func(base string, weights []int) byte {
		sum := 0
		for i, w := range weights {
			sum += int(base[i]-'0') * w
		}
		r := sum % 11
		if r < 2 {
			return '0'
		}
		return byte('0' + 11 - r)
	}

	w1 := []int{5, 4, 3, 2, 9, 8, 7, 6, 5, 4, 3, 2}
	w2 := []int{6, 5, 4, 3, 2, 9, 8, 7, 6, 5, 4, 3, 2}
	if digit(d[:12], w1) != d[12] || digit(d[:13], w2) != d[13] {
		return "", errors.New("CNPJ check digits are invalid")
	}
	return d, nil
}

// FormatCNPJ renders 14 digits as 00.000.000/0000-00.
func FormatCNPJ(d string) string {
	if len(d) != 14 {
		return d
	}
	return d[0:2] + "." + d[2:5] + "." + d[5:8] + "/" + d[8:12] + "-" + d[12:14]
}
