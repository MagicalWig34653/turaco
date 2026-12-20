package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
)

var databaseDescriptors = []Descriptor{
	{Name: "DB_HOST", Type: "string", Description: "PostgreSQL host; used with the other DB_* settings when DATABASE_URL is empty (container deployments)."},
	{Name: "DB_PORT", Type: "int", Default: "5432", Description: "PostgreSQL port (with DB_HOST)."},
	{Name: "DB_NAME", Type: "string", Default: "turaco", Description: "PostgreSQL database (with DB_HOST)."},
	{Name: "DB_USER", Type: "string", Default: "turaco", Description: "PostgreSQL user (with DB_HOST)."},
	{Name: "DB_PASSWORD_FILE", Type: "string", Secret: true, Description: "Path to a file with the database password (Docker secret); wins over DB_PASSWORD (with DB_HOST)."},
	{Name: "DB_PASSWORD", Type: "string", Secret: true, Description: "Database password when no password file is used (with DB_HOST)."},
	{Name: "DB_SSLMODE", Type: "string", Default: "prefer", Description: "libpq sslmode of the connection built from DB_HOST."},
}

func init() { Registry = append(Registry, databaseDescriptors...) }

// DatabaseURL returns DATABASE_URL, or builds it from the DB_* settings. It is empty when neither is configured.
func DatabaseURL() (string, error) {
	if u := os.Getenv("DATABASE_URL"); u != "" {
		return u, nil
	}
	host := os.Getenv("DB_HOST")
	if host == "" {
		return "", nil
	}
	password := os.Getenv("DB_PASSWORD")
	if path := os.Getenv("DB_PASSWORD_FILE"); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("DB_PASSWORD_FILE: %w", err)
		}
		password = strings.TrimRight(string(raw), "\r\n")
	}
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(getenv("DB_USER", "turaco"), password),
		Host:     net.JoinHostPort(host, getenv("DB_PORT", "5432")),
		Path:     "/" + getenv("DB_NAME", "turaco"),
		RawQuery: url.Values{"sslmode": {getenv("DB_SSLMODE", "prefer")}}.Encode(),
	}
	return u.String(), nil
}
