// Package webui 嵌入编译后的前端单页应用（SPA）静态资源。
package webui

import "embed"

// DistFS 嵌入编译后的 Vue SPA 静态资源。
// 在编译 Go 服务端前，需先构建前端产物到此目录：
//
//	cd web && npm run build
//
//go:embed all:dist
var DistFS embed.FS
