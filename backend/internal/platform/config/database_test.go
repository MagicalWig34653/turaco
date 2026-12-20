package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDatabaseURL(t *testing.T) {
	pw := filepath.Join(t.TempDir(), "db_password")
	if err := os.WriteFile(pw, []byte("p@ss:w/rd\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"DATABASE_URL", "DB_HOST", "DB_PORT", "DB_NAME", "DB_USER", "DB_PASSWORD", "DB_PASSWORD_FILE", "DB_SSLMODE"} {
		t.Setenv(k, "")
	}
	if got, err := DatabaseURL(); err != nil || got != "" {
		t.Fatalf("unset: %q %v", got, err)
	}
	t.Setenv("DB_HOST", "db.example.internal")
	t.Setenv("DB_PASSWORD_FILE", pw)
	got, err := DatabaseURL()
	if want := "postgres://turaco:p%40ss%3Aw%2Frd@db.example.internal:5432/turaco?sslmode=prefer"; err != nil || got != want {
		t.Fatalf("parts: %q %v", got, err)
	}
	t.Setenv("DB_HOST", "2001:db8::1")
	t.Setenv("DB_PORT", "6432")
	t.Setenv("DB_USER", "app")
	t.Setenv("DB_NAME", "desk")
	t.Setenv("DB_SSLMODE", "require")
	got, err = DatabaseURL()
	if want := "postgres://app:p%40ss%3Aw%2Frd@[2001:db8::1]:6432/desk?sslmode=require"; err != nil || got != want {
		t.Fatalf("all parts: %q %v", got, err)
	}
	t.Setenv("DB_PASSWORD_FILE", pw+".missing")
	if _, err := DatabaseURL(); err == nil {
		t.Fatal("missing password file accepted")
	}
	t.Setenv("DATABASE_URL", "postgres://x/y")
	if got, err := DatabaseURL(); err != nil || got != "postgres://x/y" {
		t.Fatalf("explicit URL wins: %q %v", got, err)
	}
}
