// Package migrations 嵌入数据库 goose 迁移 SQL 文件。
package migrations

import "embed"

// FS 嵌入 goose 迁移文件，供服务启动时执行。
//
//go:embed *.sql
var FS embed.FS
