package alerts

import (
	"math"
	"strconv"
	"strings"
)

// Formato es-PY para los textos de los avisos, igual que frontend/src/app/format.ts:
// punto de miles, coma decimal, espacio duro antes de la unidad y signo menos tipográfico.
const (
	nbsp  = "\u00a0"
	minus = "\u2212"
)

// decimal formatea con min a max decimales (recorta ceros sobrantes hasta min).
func decimal(value float64, minDigits, maxDigits int) string {
	abs := math.Abs(value)
	text := strconv.FormatFloat(abs, 'f', maxDigits, 64)
	whole, frac, _ := strings.Cut(text, ".")
	for len(frac) > minDigits && strings.HasSuffix(frac, "0") {
		frac = frac[:len(frac)-1]
	}
	var b strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(r)
	}
	if frac != "" {
		b.WriteByte(',')
		b.WriteString(frac)
	}
	return b.String()
}

func sign(value float64) string {
	if value < 0 {
		return minus
	}
	return ""
}

// formatUSD sigue formatPrice: 2 decimales desde 1 dólar, 4 desde un centavo y hasta 8 por debajo.
func formatUSD(value float64) string {
	abs := math.Abs(value)
	switch {
	case abs >= 1:
		return sign(value) + "$" + decimal(value, 2, 2)
	case abs >= 0.01:
		return sign(value) + "$" + decimal(value, 4, 4)
	default:
		return sign(value) + "$" + decimal(value, 2, 8)
	}
}

// formatPYG sigue formatGuarani: sin decimales, salvo tasas menores a ₲ 100.
func formatPYG(value float64) string {
	abs := math.Abs(value)
	digits := 0
	if abs > 0 && abs < 100 {
		digits = 2
	}
	return sign(value) + "₲" + nbsp + decimal(math.Round(value*100)/100, digits, digits)
}

// formatPercent da `5,20 %` (sin signo: el verbo ya dice si sube o baja).
func formatPercent(value float64) string {
	return decimal(math.Abs(value), 2, 2) + nbsp + "%"
}
