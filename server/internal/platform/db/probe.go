// Package db 提供 PostgreSQL DSN 构造、环境探测与扩展修复 SQL 生成功能。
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

// requiredExtensions 列出 SynapWiki 运行必需的 PostgreSQL 扩展名称。
var requiredExtensions = []string{"pgcrypto", "vector", "pg_trgm", "ltree"}

// ProbeInput 是图形化配库表单字段或完整 DSN 字符串。
type ProbeInput struct {
	// DSN 为完整 PostgreSQL 连接串；非空时优先使用并忽略其余分项字段。
	DSN string `json:"dsn"`
	// Host 为数据库主机名或 IP 地址。
	Host string `json:"host"`
	// Port 为数据库端口号；为 0 时默认使用 5432，有效范围 1~65535。
	Port int `json:"port"`
	// Database 为目标数据库名。
	Database string `json:"database"`
	// Username 为连接数据库的用户名。
	Username string `json:"username"`
	// Password 为连接数据库的密码，可为空字符串。
	Password string `json:"password"`
	// SSLMode 为 PostgreSQL SSL 连接模式；为空时默认使用 "disable"。
	SSLMode string `json:"sslmode"`
}

// ProbeResult 是不落盘的数据库探测结果。
type ProbeResult struct {
	// OK 表示全部必需扩展均已安装、数据库状态就绪。
	OK bool `json:"ok"`
	// PostgresVersion 为数据库服务端返回的版本字符串（SHOW server_version）。
	PostgresVersion string `json:"postgres_version"`
	// InstalledExts 为已安装的必需扩展列表。
	InstalledExts []string `json:"installed_extensions"`
	// MissingExts 为尚未安装的必需扩展列表。
	MissingExts []string `json:"missing_extensions"`
	// RepairSQL 为缺失扩展对应的 CREATE EXTENSION 语句，全部齐全时为空。
	RepairSQL string `json:"repair_sql,omitempty"`
	// CanCreateExtension 表示当前账号是否有权且环境支持创建全部缺失扩展。
	CanCreateExtension bool `json:"can_create_extension"`
	// SchemaState 表示 public schema 表状态："empty" 为无基表，"existing" 为已有表。
	SchemaState string `json:"schema_state"`
}

// BuildDSN 把表单字段拼成 postgres URL，日志侧不得回显返回值（含密码凭据）。
func BuildDSN(input ProbeInput) (string, error) {
	// 优先检查是否直接传入了完整 DSN。
	if raw := strings.TrimSpace(input.DSN); raw != "" {
		// 解析 DSN 结构。
		parsed, err := url.Parse(raw)
		// 校验解析成功、协议为 postgres/postgresql 且包含主机部分。
		if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") || parsed.Host == "" {
			return "", fmt.Errorf("invalid postgres dsn")
		}
		// 校验通过，原样返回去除首尾空白后的 DSN。
		return raw, nil
	}
	// 分项表单模式下要求主机、用户名和数据库名均非空。
	if strings.TrimSpace(input.Host) == "" || strings.TrimSpace(input.Username) == "" || strings.TrimSpace(input.Database) == "" {
		return "", fmt.Errorf("host, username and database are required")
	}
	// 读取端口号，未填写时回落至 PostgreSQL 默认端口 5432。
	port := input.Port
	if port == 0 {
		port = 5432
	}
	// 校验端口号位于合法 TCP 端口范围内。
	if port < 1 || port > 65535 {
		return "", fmt.Errorf("invalid port")
	}
	// 读取 SSL 模式，未填写时默认关闭 TLS。
	sslmode := input.SSLMode
	if sslmode == "" {
		sslmode = "disable"
	}
	// 构造标准 postgres URL 对象，使用 JoinHostPort 兼容 IPv6 地址。
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(input.Username, input.Password),
		Host:   net.JoinHostPort(input.Host, fmt.Sprintf("%d", port)),
		Path:   "/" + input.Database,
	}
	// 写入 sslmode 查询参数。
	q := u.Query()
	q.Set("sslmode", sslmode)
	u.RawQuery = q.Encode()
	// 序列化为连接字符串并返回。
	return u.String(), nil
}

// Probe 使用 5 秒超时检测数据库连通性、版本、必需扩展状态与 public schema 是否为空。
func Probe(ctx context.Context, databaseURL string) (ProbeResult, error) {
	// 派生带 5 秒超时的上下文，避免连接挂起阻塞配库接口。
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	// 函数退出时释放超时定时器资源。
	defer cancel()

	// 建立单次探测连接。
	conn, err := pgx.Connect(ctx, databaseURL)
	// 连接失败时返回空结果与错误。
	if err != nil {
		return ProbeResult{}, err
	}
	// 函数退出时关闭探测连接。
	defer conn.Close(ctx)

	// 初始化结果切片为空数组，确保 JSON 序列化输出 [] 而非 null。
	result := ProbeResult{InstalledExts: []string{}, MissingExts: []string{}}
	// 查询 PostgreSQL 服务端版本。
	if err := conn.QueryRow(ctx, "SHOW server_version").Scan(&result.PostgresVersion); err != nil {
		return ProbeResult{}, err
	}

	// 记录当前数据库已安装的扩展集合。
	installed := map[string]bool{}
	// 查询 pg_extension 获取已安装扩展名。
	rows, err := conn.Query(ctx, "SELECT extname FROM pg_extension")
	// 查询失败时直接返回错误。
	if err != nil {
		return ProbeResult{}, err
	}
	// 遍历结果行并填充已安装扩展映射。
	for rows.Next() {
		var name string
		// 读取扩展名，扫描失败时显式关闭结果集后返回错误。
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return ProbeResult{}, err
		}
		installed[name] = true
	}
	// 主动关闭结果集以释放当前连接供后续查询复用。
	rows.Close()

	// 记录 PostgreSQL 实例磁盘上可安装的扩展集合。
	available := map[string]bool{}
	// 查询 pg_available_extensions 获取可用扩展名。
	availRows, err := conn.Query(ctx, "SELECT name FROM pg_available_extensions")
	// 查询失败时直接返回错误。
	if err != nil {
		return ProbeResult{}, err
	}
	// 遍历结果行并填充可用扩展映射。
	for availRows.Next() {
		var name string
		// 读取扩展名，扫描失败时显式关闭结果集后返回错误。
		if err := availRows.Scan(&name); err != nil {
			availRows.Close()
			return ProbeResult{}, err
		}
		available[name] = true
	}
	// 主动关闭结果集以释放连接。
	availRows.Close()

	// 记录标记为 trusted 的扩展（PostgreSQL 13+ 允许拥有 CREATE 权限的普通用户安装 trusted 扩展）。
	trusted := map[string]bool{}
	// 查询各扩展是否存在 trusted 版本；老版本或无权读取时忽略错误并保守按非 trusted 处理。
	trustRows, err := conn.Query(ctx, "SELECT name, bool_or(trusted) FROM pg_available_extension_versions GROUP BY name")
	if err == nil {
		// 遍历聚合结果并记录 trusted 标记。
		for trustRows.Next() {
			var name string
			var isTrusted bool
			// 仅在扫描成功时写入映射。
			if scanErr := trustRows.Scan(&name, &isTrusted); scanErr == nil {
				trusted[name] = isTrusted
			}
		}
		// 关闭结果集释放连接。
		trustRows.Close()
	}

	// 检查当前连接角色是否为超级用户（失败时默认 false）。
	var superuser bool
	_ = conn.QueryRow(ctx, "SELECT rolsuper FROM pg_roles WHERE rolname = current_user").Scan(&superuser)
	// 检查当前角色对当前数据库是否拥有 CREATE 权限（失败时默认 false）。
	var hasDBCreate bool
	_ = conn.QueryRow(ctx, "SELECT has_database_privilege(current_database(), 'CREATE')").Scan(&hasDBCreate)

	// 标记所有缺失扩展是否都能由当前账号自动创建。
	allMissingCreatable := true
	// 遍历必需扩展并分类为已安装或缺失。
	for _, name := range requiredExtensions {
		// 已安装的扩展直接归入 InstalledExts。
		if installed[name] {
			result.InstalledExts = append(result.InstalledExts, name)
			continue
		}
		// 缺失扩展归入 MissingExts。
		result.MissingExts = append(result.MissingExts, name)
		// 扩展不可用，或当前用户既非超级用户也不满足“有 CREATE 权限且扩展为 trusted”时，无法自动创建。
		if !available[name] || (!superuser && !(hasDBCreate && trusted[name])) {
			allMissingCreatable = false
		}
	}
	// 根据是否存在缺失扩展设置自动创建能力与 DBA 修复 SQL。
	if len(result.MissingExts) > 0 {
		result.CanCreateExtension = allMissingCreatable
		result.RepairSQL = RepairSQL(result.MissingExts)
	} else {
		// 没有缺失扩展时标记为可创建（无需人工介入）。
		result.CanCreateExtension = true
	}

	// 统计 public schema 下的基表数量，用于判断目标库是否为空库。
	var tableCount int
	if err := conn.QueryRow(ctx, `
		SELECT COUNT(*) FROM information_schema.tables
		WHERE table_schema = 'public' AND table_type = 'BASE TABLE'
	`).Scan(&tableCount); err != nil {
		return ProbeResult{}, err
	}
	// 按表数量区分空库与已有表结构。
	if tableCount == 0 {
		result.SchemaState = "empty"
	} else {
		result.SchemaState = "existing"
	}
	// 仅当全部必需扩展均已安装时判定探测通过。
	result.OK = len(result.MissingExts) == 0
	// 返回完整探测结果。
	return result, nil
}

// RepairSQL 为缺失扩展生成需 DBA 预执行的安装 SQL 语句。
func RepairSQL(missing []string) string {
	// 按缺失扩展数量预分配输出切片。
	lines := make([]string, 0, len(missing))
	// 为每个缺失扩展生成幂等的 CREATE EXTENSION 语句。
	for _, name := range missing {
		lines = append(lines, fmt.Sprintf("CREATE EXTENSION IF NOT EXISTS %s;", name))
	}
	// 使用换行符拼接为多行 SQL 文本返回。
	return strings.Join(lines, "\n")
}
