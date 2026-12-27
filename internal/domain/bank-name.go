package domain

import "strings"

// bankNames are the banks by COMPE code, for the connectors that do not say which bank the account is of.
var bankNames = map[string]string{
	"001": "Banco do Brasil", "004": "Banco do Nordeste", "021": "Banestes", "033": "Santander", "041": "Banrisul", "070": "BRB",
	"077": "Inter", "085": "Ailos", "102": "XP Investimentos", "104": "Caixa", "133": "Cresol", "136": "Unicred", "197": "Stone",
	"208": "BTG Pactual", "212": "Original", "237": "Bradesco", "260": "Nubank", "290": "PagBank", "323": "Mercado Pago", "336": "C6 Bank",
	"341": "Itaú", "348": "XP", "380": "PicPay", "389": "Mercantil", "403": "Cora", "422": "Safra", "536": "Neon", "655": "Votorantim",
	"748": "Sicredi", "756": "Sicoob",
}

// BankNameByCompe returns the bank of a COMPE code, or empty.
func BankNameByCompe(code string) string { return bankNames[code] }

// SameBank tells whether two names may be of the same bank, such as "Itaú" and "Itaú Empresas". It is only a hint: the
// account number has to be the same too.
func SameBank(a, b string) bool {
	first, second := "_"+Slugify(a)+"_", "_"+Slugify(b)+"_"
	if first == "__" || second == "__" {
		return false
	}

	return strings.Contains(first, second) || strings.Contains(second, first)
}
