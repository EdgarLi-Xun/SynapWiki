// 本文件测试数据库探测。
package db

import (
	"strings"
	"testing"
)

// TestBuildDSNFromFields 验证 Build DSN From Fields。
func TestBuildDSNFromFields(t *testing.T) {
	dsn, err := BuildDSN(ProbeInput{
		Host:     "127.0.0.1",
		Port:     5432,
		Database: "synapwiki",
		Username: "synapwiki",
		Password: "secret",
		SSLMode:  "disable",
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(dsn, "127.0.0.1:5432") || !strings.Contains(dsn, "/synapwiki") {
		t.Fatalf("dsn = %s", dsn)
	}
}

// TestRepairSQL 验证 Repair SQL。
func TestRepairSQL(t *testing.T) {
	sql := RepairSQL([]string{"vector", "ltree"})
	if !strings.Contains(sql, "CREATE EXTENSION IF NOT EXISTS vector;") {
		t.Fatalf("sql = %s", sql)
	}
	if !strings.Contains(sql, "CREATE EXTENSION IF NOT EXISTS ltree;") {
		t.Fatalf("sql = %s", sql)
	}
}

// TestBuildDSNRejectsInvalidSchemeAndPort 验证 Build DSN Rejects Invalid Scheme And Port。
func TestBuildDSNRejectsInvalidSchemeAndPort(t *testing.T) {
	if _, err := BuildDSN(ProbeInput{DSN: "http://127.0.0.1:8080/db"}); err == nil {
		t.Fatal("expected non-postgres dsn to fail")
	}
	if _, err := BuildDSN(ProbeInput{Host: "127.0.0.1", Port: 70000, Database: "db", Username: "u"}); err == nil {
		t.Fatal("expected invalid port to fail")
	}
}
