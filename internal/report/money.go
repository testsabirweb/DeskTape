package report

import (
	"strconv"
	"strings"
)

var symbols = map[string]string{
	"INR": "₹",
	"USD": "$",
	"EUR": "€",
	"GBP": "£",
}

// FormatMoney renders integer currency minor units (paise for INR) as a
// signed amount with thousands separators: "-₹1,234.56". Currencies without
// a known symbol are prefixed with their code: "INR 1,234.56".
func FormatMoney(minor int64, currency string) string {
	sign := ""
	if minor < 0 {
		sign = "-"
		minor = -minor
	}
	whole := strconv.FormatInt(minor/100, 10)
	frac := minor % 100
	grouped := group(whole)
	sym, ok := symbols[currency]
	if ok {
		return sign + sym + grouped + "." + pad2(frac)
	}
	return sign + currency + " " + grouped + "." + pad2(frac)
}

func group(digits string) string {
	if len(digits) <= 3 {
		return digits
	}
	var b strings.Builder
	first := len(digits) % 3
	if first > 0 {
		b.WriteString(digits[:first])
	}
	for i := first; i < len(digits); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(digits[i : i+3])
	}
	return b.String()
}

func pad2(n int64) string {
	if n < 10 {
		return "0" + strconv.FormatInt(n, 10)
	}
	return strconv.FormatInt(n, 10)
}
