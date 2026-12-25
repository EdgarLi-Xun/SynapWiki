package db

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var requiredExtensions = []string{"pgcrypto", "vector", "pg_trgm", "ltree"}

// ProbeInput 是图形化配库表单或 DSN。
type ProbeInput struct {
	DSN      string `json:"dsn"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Database string `json:"database"`
	Username string `json:"username"`
	Password string `json:"password"`
	SSLMode  string `json:"sslmode"`
}

// ProbeResult 是不落盘的数据库探测结果。
type ProbeResult struct {
	OK                 bool     `json:"ok"`
	PostgresVersion    string   `json:"postgres_version"`
	InstalledExts      []string `json:"installed_extensions"`
	MissingExts        []string `json:"missing_extensions"`
	RepairSQL          string   `json:"repair_sql,omitempty"`
	CanCreateExtension bool     `json:"can_create_extension"`
	SchemaState        string   `json:"schema_state"`
}

// BuildDSN 把表单字段拼成 postgres URL，日志侧不得回显返回值。
func BuildDSN(input ProbeInput) (string, error) {
	if raw := strings.TrimSpace(input.DSN); raw != "" {
		parsed, err := url.Parse(raw)
		if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") || parsed.Host == "" {
			return "", fmt.Errorf("invalid postgres dsn")
		}
		return raw, nil
	}
	if strings.TrimSpace(input.Host) == "" || strings.TrimSpace(input.Username) == "" || strings.TrimSpace(input.Database) == "" {
		return "", fmt.Errorf("host, username and database are required")
	}
	port := input.Port
	if port == 0 {
		port = 5432
	}
	if port < 1 || port > 65535 {
		return "", fmt.Errorf("invalid port")
	}
	sslmode := input.SSLMode
	if sslmode == "" {
		sslmode = "disable"
	}
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(input.Username, input.Password),
		Host:   net.JoinHostPort(input.Host, fmt.Sprintf("%d", port)),
		Path:   "/" + input.Database,
	}
	q := u.Query()
	q.Set("sslmode", sslmode)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// Probe 使用 5 秒超时检测连通性、版本、扩展与库状态。
func Probe(ctx context.Context, databaseURL string) (ProbeResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return ProbeResult{}, err
	}
	defer conn.Close(ctx)

	result := ProbeResult{InstalledExts: []string{}, MissingExts: []string{}}
	if err := conn.QueryRow(ctx, "SHOW server_version").Scan(&result.PostgresVersion); err != nil {
		return ProbeResult{}, err
	}

	installed := map[string]bool{}
	rows, err := conn.Query(ctx, "SELECT extname FROM pg_extension")
	if err != nil {
		return ProbeResult{}, err
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return ProbeResult{}, err
		}
		installed[name] = true
	}
	rows.Close()

	available := map[string]bool{}
	availRows, err := conn.Query(ctx, "SELECT name FROM pg_available_extensions")
	if err != nil {
		return ProbeResult{}, err
	}
	for availRows.Next() {
		var name string
		if err := availRows.Scan(&name); err != nil {
			availRows.Close()
			return ProbeResult{}, err
		}
		available[name] = true
	}
	availRows.Close()

	trusted := map[string]bool{}
	trustRows, err := conn.Query(ctx, "SELECT name, bool_or(trusted) FROM pg_available_extension_versions GROUP BY name")
	if err == nil {
		for trustRows.Next() {
			var name string
			var isTrusted bool
			if scanErr := trustRows.Scan(&name, &isTrusted); scanErr == nil {
				trusted[name] = isTrusted
			}
		}
		trustRows.Close()
	}

	var superuser bool
	_ = conn.QueryRow(ctx, "SELECT rolsuper FROM pg_roles WHERE rolname = current_user").Scan(&superuser)
	var hasDBCreate bool
	_ = conn.QueryRow(ctx, "SELECT has_database_privilege(current_database(), 'CREATE')").Scan(&hasDBCreate)

	allMissingCreatable := true
	for _, name := range requiredExtensions {
		if installed[name] {
			result.InstalledExts = append(result.InstalledExts, name)
			continue
		}
		result.MissingExts = append(result.MissingExts, name)
		if !available[name] || (!superuser && !(hasDBCreate && trusted[name])) {
			allMissingCreatable = false
		}
	}
	if len(result.MissingExts) > 0 {
		result.CanCreateExtension = allMissingCreatable
		result.RepairSQL = RepairSQL(result.MissingExts)
	} else {
		result.CanCreateExtension = true
	}

	var tableCount int
	if err := conn.QueryRow(ctx, `
		SELECT COUNT(*) FROM information_schema.tables
		WHERE table_schema = 'public' AND table_type = 'BASE TABLE'
	`).Scan(&tableCount); err != nil {
		return ProbeResult{}, err
	}
	if tableCount == 0 {
		result.SchemaState = "empty"
	} else {
		result.SchemaState = "existing"
	}
	result.OK = len(result.MissingExts) == 0
	return result, nil
}

// RepairSQL 生成需 DBA 预执行的扩展安装语句。
func RepairSQL(missing []string) string {
	lines := make([]string, 0, len(missing))
	for _, name := range missing {
		lines = append(lines, fmt.Sprintf("CREATE EXTENSION IF NOT EXISTS %s;", name))
	}
	return strings.Join(lines, "\n")
}
