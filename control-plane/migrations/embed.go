// Package migrations содержит встроенные в бинарь SQL-миграции CP.
package migrations

import "embed"

// FS — встроенные миграции (применяются по порядку имён файлов).
//
//go:embed *.sql
var FS embed.FS
