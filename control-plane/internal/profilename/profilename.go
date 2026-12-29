// Package profilename формирует короткое техническое имя профиля,
// совместимое с импортом конфигураций в AmneziaWG/WireGuard на Android (≤15
// ASCII-символов) и с именами файлов на всех платформах.
//
// Формат: {node}-{proto}-{route}-{dev}{nn}
// Пример: rv-awg-d-ph01
package profilename

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"avari-control-plane/internal/protocolcatalog"
)

// MaxLen — максимальная длина технического имени (без расширения файла).
const MaxLen = 15

var nodeCodes = map[string]string{
	"rivendell": "rv",
	"bree":      "br",
	"narsil":    "ns",
	"angmar":    "ag",
	"isengard":  "is",
	"mithlond":  "mt",
}

var deviceCodes = map[string]string{
	"phone":  "ph",
	"laptop": "lt",
	"pc":     "pc",
	"tablet": "tb",
	"router": "rt",
	"tv":     "tv",
}

var (
	tvWord  = regexp.MustCompile(`(^|[^a-z])tv([^a-z]|$)`)
	validRe = regexp.MustCompile(`^[a-z0-9]{2}-(` + protocolcatalog.ProfileCodePattern + `)-[dc]-(ph|lt|pc|tb|rt|tv)[0-9]{2,3}$`)
)

// NodeCode возвращает 2-буквенный код узла. Для известных узлов используется
// фиксированная таблица, для остальных — первые 2 ASCII-буквы/цифры имени.
func NodeCode(displayName string) string {
	key := strings.ToLower(strings.TrimSpace(displayName))
	if code, ok := nodeCodes[key]; ok {
		return code
	}
	var b strings.Builder
	for _, r := range key {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			if b.Len() == 2 {
				break
			}
		}
	}
	switch b.Len() {
	case 0:
		return "nd"
	case 1:
		return b.String() + "x"
	default:
		return b.String()
	}
}

// ProtocolCode возвращает код протокола из канонического каталога.
func ProtocolCode(protocol string) string {
	if code, ok := protocolcatalog.CredentialProfileCode(strings.ToLower(strings.TrimSpace(protocol))); ok {
		return code
	}
	return "xx"
}

// RouteCode возвращает d для direct и c для cascade.
func RouteCode(route string) string {
	if strings.EqualFold(strings.TrimSpace(route), "cascade") {
		return "c"
	}
	return "d"
}

// DeviceFromLabel повторяет эвристику клиента (guessDevice) и возвращает
// идентификатор устройства: phone/laptop/pc/tablet/router/tv.
func DeviceFromLabel(label string) string {
	l := strings.ToLower(label)
	switch {
	case containsAny(l, "ноут", "laptop", "macbook", "макбук"):
		return "laptop"
	case containsAny(l, "телефон", "phone", "android", "iphone", "айфон"):
		return "phone"
	case containsAny(l, "планшет", "tablet", "ipad", "айпад"):
		return "tablet"
	case containsAny(l, "роутер", "router", "wifi", "wi-fi"):
		return "router"
	case strings.Contains(l, "телевизор") || tvWord.MatchString(l) || strings.Contains(l, "приставк"):
		return "tv"
	case containsAny(l, "пк", "pc", "компьютер", "desktop", "windows", "linux", "mac"):
		return "pc"
	default:
		return "pc"
	}
}

// DeviceCode возвращает 2-буквенный код устройства.
func DeviceCode(device string) string {
	if code, ok := deviceCodes[strings.ToLower(strings.TrimSpace(device))]; ok {
		return code
	}
	return "pc"
}

// Base возвращает имя без порядкового номера: {node}-{proto}-{route}-{dev}.
func Base(nodeDisplayName, protocol, route, label string) string {
	return fmt.Sprintf("%s-%s-%s-%s",
		NodeCode(nodeDisplayName),
		ProtocolCode(protocol),
		RouteCode(route),
		DeviceCode(DeviceFromLabel(label)),
	)
}

// FormatSequence форматирует номер: 01..99, далее без ведущих нулей.
func FormatSequence(seq int) string {
	if seq < 1 {
		seq = 1
	}
	if seq <= 99 {
		return fmt.Sprintf("%02d", seq)
	}
	return strconv.Itoa(seq)
}

// WithSequence добавляет к Base порядковый номер.
func WithSequence(base string, seq int) string {
	return base + FormatSequence(seq)
}

// Next выбирает следующий свободный номер для base среди existing имён.
func Next(existing []string, base string) string {
	max := 0
	for _, name := range existing {
		if !strings.HasPrefix(name, base) {
			continue
		}
		suffix := strings.TrimPrefix(name, base)
		if suffix == "" {
			continue
		}
		allDigits := true
		for _, r := range suffix {
			if r < '0' || r > '9' {
				allDigits = false
				break
			}
		}
		if !allDigits {
			continue
		}
		n, err := strconv.Atoi(suffix)
		if err != nil {
			continue
		}
		if n > max {
			max = n
		}
	}
	return WithSequence(base, max+1)
}

// Valid проверяет формат и длину технического имени.
func Valid(name string) bool {
	return len(name) <= MaxLen && validRe.MatchString(name)
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}
