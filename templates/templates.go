// Package templates 把 cta init 的範本包進程式。
// 每個資料夾是一個範本，common 每個範本都會複製；加範本只要加資料夾。
package templates

import "embed"

// all: 才會包進 . 和 _ 開頭的檔案。
//
//go:embed all:*
var FS embed.FS
