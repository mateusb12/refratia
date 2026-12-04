package database

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	defaultDatabase      = "refratia"
	defaultAdminDatabase = "postgres"
	defaultPort          = 5432
)

var databaseNamePattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// Config contains the connection settings for the RefratIA PostgreSQL database.
// DATABASE_URL takes precedence over the individual POSTGRES_* variables.
type Config struct {
	URL           string
	Host          string
	Port          int
	User          string
	Password      string
	Name          string
	SSLMode       string
	AdminDatabase string
	// ExplicitName is POSTGRES_DB exactly as set (empty when unset), so a
	// conflicting DATABASE_URL can be told apart from the default name.
	ExplicitName string
}

// ConfigFromEnv reads the same environment contract used by wallet-analysis.
func ConfigFromEnv() Config {
	return Config{
		URL:           os.Getenv("DATABASE_URL"),
		Host:          os.Getenv("POSTGRES_HOST"),
		Port:          envInt("POSTGRES_PORT", defaultPort),
		User:          os.Getenv("POSTGRES_USER"),
		Password:      os.Getenv("POSTGRES_PASSWORD"),
		Name:          EnvOr("POSTGRES_DB", defaultDatabase),
		SSLMode:       EnvOr("POSTGRES_SSLMODE", "disable"),
		AdminDatabase: EnvOr("POSTGRES_ADMIN_DB", defaultAdminDatabase),
		ExplicitName:  strings.TrimSpace(os.Getenv("POSTGRES_DB")),
	}
}

// resolved makes DATABASE_URL and POSTGRES_DB agree on one database name.
// Production once ran with DATABASE_URL=.../postgres and POSTGRES_DB=refratia:
// ensureDatabase prepared "refratia" while every read and write went to
// "postgres", so SQL rows were split across two databases without any error.
// A conflict is refused instead of silently picking one side.
func (config Config) resolved() (Config, error) {
	if config.URL == "" {
		return config, nil
	}
	parsed, err := url.Parse(config.URL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return config, fmt.Errorf("invalid DATABASE_URL")
	}
	urlName := strings.TrimPrefix(parsed.Path, "/")
	if urlName == "" {
		return config, fmt.Errorf("DATABASE_URL must name a database")
	}
	if config.ExplicitName != "" && config.ExplicitName != urlName {
		return config, fmt.Errorf("DATABASE_URL selects database %q but POSTGRES_DB is %q; refusing to start until both name the same database", urlName, config.ExplicitName)
	}
	config.Name = urlName
	return config, nil
}

type DB struct {
	Gorm *gorm.DB
}

// Open ensures the configured database exists, then opens and pings a pool.
func Open(ctx context.Context, config Config) (*DB, error) {
	config, err := config.resolved()
	if err != nil {
		return nil, err
	}
	if err := ensureDatabase(ctx, config); err != nil {
		return nil, err
	}

	gormDB, err := gorm.Open(postgres.Open(config.dsn()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return nil, fmt.Errorf("create postgres ORM connection: %w", err)
	}
	if err := profileSQL(gormDB); err != nil {
		return nil, fmt.Errorf("profile postgres: %w", err)
	}
	sqlDB, err := gormDB.DB()
	if err != nil {
		return nil, fmt.Errorf("get postgres SQL connection: %w", err)
	}
	if err := sqlDB.PingContext(ctx); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}

	return &DB{Gorm: gormDB}, nil
}

// ensureDatabase creates the configured database when it does not exist.
// The PostgreSQL user must be allowed to connect to the admin database and
// create databases (usually CREATEDB or an administrative role).
func ensureDatabase(ctx context.Context, config Config) error {
	if !databaseNamePattern.MatchString(config.Name) {
		return fmt.Errorf("invalid postgres database name %q", config.Name)
	}

	adminDSN, err := config.adminDSN()
	if err != nil {
		return err
	}
	adminPool, err := pgxpool.New(ctx, adminDSN)
	if err != nil {
		return fmt.Errorf("connect to postgres admin database: %w", err)
	}
	defer adminPool.Close()

	if err := adminPool.Ping(ctx); err != nil {
		return fmt.Errorf("ping postgres admin database: %w", err)
	}

	exists, err := databaseExists(ctx, adminPool, config.Name)
	if err != nil {
		return fmt.Errorf("check postgres database: %w", err)
	}
	if exists {
		return nil
	}

	if _, err := adminPool.Exec(ctx, "CREATE DATABASE "+quoteIdentifier(config.Name)); err != nil {
		// Another process may have created it between the existence check and
		// CREATE DATABASE. Confirm that case before returning the original error.
		if exists, _ := databaseExists(ctx, adminPool, config.Name); !exists {
			return fmt.Errorf("create postgres database %q: %w", config.Name, err)
		}
	}
	return nil
}

func (db *DB) Close() {
	if db != nil && db.Gorm != nil {
		if sqlDB, err := db.Gorm.DB(); err == nil {
			_ = sqlDB.Close()
		}
	}
}

func (config Config) dsn() string {
	if config.URL != "" {
		return config.URL
	}
	return config.dsnForDatabase(config.Name)
}

func (config Config) adminDSN() (string, error) {
	if config.URL == "" {
		return config.dsnForDatabase(config.AdminDatabase), nil
	}

	parsed, err := url.Parse(config.URL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("invalid DATABASE_URL")
	}
	parsed.Path = "/" + config.AdminDatabase
	return parsed.String(), nil
}

func (config Config) dsnForDatabase(database string) string {
	return fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=%s",
		url.QueryEscape(config.User),
		url.QueryEscape(config.Password),
		config.Host,
		config.Port,
		database,
		url.QueryEscape(config.SSLMode),
	)
}

func databaseExists(ctx context.Context, pool *pgxpool.Pool, name string) (bool, error) {
	var exists bool
	err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", name).Scan(&exists)
	return exists, err
}

func quoteIdentifier(identifier string) string {
	return `"` + strings.ReplaceAll(identifier, `"`, `""`) + `"`
}

func envInt(name string, fallback int) int {
	value, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name)))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

// EnvOr is the trimmed value of the variable name, or fallback when it is
// unset or blank. shared/config uses it too (config imports database, so the
// helper lives here).
func EnvOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
