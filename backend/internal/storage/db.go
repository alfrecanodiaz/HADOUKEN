package storage

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

// Dialect es el motor de base de datos detrás de un Store.
type Dialect string

const (
	// SQLite queda para desarrollo local y pruebas: un archivo, sin servidor.
	SQLite Dialect = "sqlite"
	// Postgres es el motor de producción (Neon), con sesiones compartidas y
	// advisory locks para coordinar los workers entre instancias.
	Postgres Dialect = "postgres"
)

// migrationLockKey serializa las migraciones si arrancan dos instancias a la vez.
const migrationLockKey int64 = 0x4841444F // "HADO"

//go:embed migrations/sqlite/*.sql migrations/postgres/*.sql
var migrationFiles embed.FS

type Store struct {
	db      *sql.DB
	dialect Dialect
}

// IsPostgresURL indica si una cadena de conexión apunta a Postgres.
func IsPostgresURL(dsn string) bool {
	lower := strings.ToLower(strings.TrimSpace(dsn))
	return strings.HasPrefix(lower, "postgres://") || strings.HasPrefix(lower, "postgresql://")
}

// Open abre la base indicada y aplica las migraciones pendientes. Una URL
// postgres:// o postgresql:// usa Postgres; cualquier otra cosa se toma como
// ruta de un archivo SQLite.
func Open(dsn string) (*Store, error) {
	if IsPostgresURL(dsn) {
		return openPostgres(dsn)
	}
	return openSQLite(dsn)
}

func openSQLite(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("abrir SQLite: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000;`); err != nil {
		db.Close()
		return nil, fmt.Errorf("configurar SQLite: %w", err)
	}
	store := &Store{db: db, dialect: SQLite}
	if err := repairLegacyFXRates(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("actualizar tabla fx_rates: %w", err)
	}
	if err := store.migrate(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}

func openPostgres(dsn string) (*Store, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("abrir Postgres: %w", err)
	}
	// Neon gratis admite unas 100 conexiones directas; con 10 sobra para un
	// servicio y deja lugar a una segunda instancia durante un deploy.
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxIdleTime(5 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("conectar a Postgres: %w", err)
	}
	store := &Store{db: db, dialect: Postgres}
	if err := store.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

// Dialect devuelve el motor en uso.
func (s *Store) Dialect() Dialect {
	return s.dialect
}

// Ping comprueba que la base responda (para /healthz).
func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

// rb adapta los marcadores "?" de una consulta al motor: Postgres usa $1, $2…
// Las consultas del paquete no tienen "?" dentro de literales.
func (s *Store) rb(query string) string {
	if s.dialect != Postgres {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 16)
	n := 0
	for _, r := range query {
		if r == '?' {
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ts convierte una hora al formato que guarda cada motor. Se recorta a
// microsegundos (la precisión de Postgres) para que las comparaciones por
// igualdad, como en ClearStaleRanks, den lo mismo en los dos motores.
func (s *Store) ts(t time.Time) any {
	t = t.UTC().Truncate(time.Microsecond)
	if s.dialect == Postgres {
		return t
	}
	return t.Format(time.RFC3339Nano)
}

// like devuelve el operador de búsqueda sin distinguir mayúsculas.
func (s *Store) like() string {
	if s.dialect == Postgres {
		return "ILIKE"
	}
	return "LIKE"
}

// dbTime lee una hora guardada como texto RFC 3339 (SQLite) o timestamptz (Postgres).
type dbTime struct{ time.Time }

func (d *dbTime) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		d.Time = time.Time{}
	case time.Time:
		d.Time = v.UTC()
	case string:
		return d.parse(v)
	case []byte:
		return d.parse(string(v))
	default:
		return fmt.Errorf("hora con tipo inesperado %T", src)
	}
	return nil
}

func (d *dbTime) parse(value string) error {
	if value == "" {
		d.Time = time.Time{}
		return nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return err
	}
	d.Time = parsed.UTC()
	return nil
}

// dbDate lee una fecha guardada como texto YYYY-MM-DD (SQLite) o DATE (Postgres).
type dbDate string

func (d *dbDate) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		*d = ""
	case time.Time:
		*d = dbDate(v.Format("2006-01-02"))
	case string:
		*d = dbDate(v)
	case []byte:
		*d = dbDate(v)
	default:
		return fmt.Errorf("fecha con tipo inesperado %T", src)
	}
	return nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505"
	}
	return err != nil && strings.Contains(err.Error(), "UNIQUE")
}

type migration struct {
	version int
	name    string
	sql     string
}

func loadMigrations(dialect Dialect) ([]migration, error) {
	dir := "migrations/" + string(dialect)
	entries, err := fs.ReadDir(migrationFiles, dir)
	if err != nil {
		return nil, err
	}
	migrations := make([]migration, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		prefix, _, ok := strings.Cut(name, "_")
		version, err := strconv.Atoi(prefix)
		if !ok || err != nil || version <= 0 {
			return nil, fmt.Errorf("migración con nombre inválido: %s", name)
		}
		body, err := migrationFiles.ReadFile(path.Join(dir, name))
		if err != nil {
			return nil, err
		}
		migrations = append(migrations, migration{version: version, name: name, sql: string(body)})
	}
	sort.Slice(migrations, func(i, j int) bool { return migrations[i].version < migrations[j].version })
	for i := 1; i < len(migrations); i++ {
		if migrations[i].version == migrations[i-1].version {
			return nil, fmt.Errorf("migraciones con la misma versión: %s y %s", migrations[i-1].name, migrations[i].name)
		}
	}
	return migrations, nil
}

// migrate aplica, en orden y una sola vez, los archivos de migrations/<motor>.
// En Postgres todo corre en una transacción con un advisory lock, así dos
// instancias que arrancan juntas no aplican la misma migración dos veces.
func (s *Store) migrate(ctx context.Context) error {
	migrations, err := loadMigrations(s.dialect)
	if err != nil {
		return fmt.Errorf("leer migraciones: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	appliedType := "TEXT"
	if s.dialect == Postgres {
		appliedType = "TIMESTAMPTZ"
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, migrationLockKey); err != nil {
			return fmt.Errorf("bloquear migraciones: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
  version INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  applied_at `+appliedType+` NOT NULL
)`); err != nil {
		return fmt.Errorf("crear schema_migrations: %w", err)
	}
	applied := map[int]bool{}
	rows, err := tx.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var version int
		if err := rows.Scan(&version); err != nil {
			rows.Close()
			return err
		}
		applied[version] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, m := range migrations {
		if applied[m.version] {
			continue
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			return fmt.Errorf("aplicar migración %s: %w", m.name, err)
		}
		if _, err := tx.ExecContext(ctx,
			s.rb(`INSERT INTO schema_migrations(version, name, applied_at) VALUES(?, ?, ?)`),
			m.version, m.name, s.ts(time.Now())); err != nil {
			return fmt.Errorf("registrar migración %s: %w", m.name, err)
		}
	}
	return tx.Commit()
}

// SchemaVersion devuelve la última migración aplicada.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var version sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&version)
	return int(version.Int64), err
}

// repairLegacyFXRates corrige bases SQLite anteriores a la fase 2, cuya tabla
// fx_rates no tenía la columna provider (solo BCE): conserva sus filas con
// provider = 'ECB'. Corre antes de las migraciones versionadas.
func repairLegacyFXRates(db *sql.DB) error {
	hasTable, hasProvider := false, false
	rows, err := db.Query(`PRAGMA table_info(fx_rates)`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var cid, notNull, pk int
		var name, kind string
		var def sql.NullString
		if err := rows.Scan(&cid, &name, &kind, &notNull, &def, &pk); err != nil {
			rows.Close()
			return err
		}
		hasTable = true
		if name == "provider" {
			hasProvider = true
		}
	}
	rows.Close()
	if !hasTable || hasProvider {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, statement := range []string{
		`ALTER TABLE fx_rates RENAME TO fx_rates_v1`,
		`CREATE TABLE fx_rates (
  provider TEXT NOT NULL,
  base TEXT NOT NULL,
  currency TEXT NOT NULL,
  rate REAL NOT NULL,
  rate_date TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (provider, base, currency, rate_date)
)`,
		`INSERT OR IGNORE INTO fx_rates(provider, base, currency, rate, rate_date, updated_at)
SELECT 'ECB', base, currency, rate, rate_date, updated_at FROM fx_rates_v1`,
		`DROP TABLE fx_rates_v1`,
	} {
		if _, err := tx.Exec(statement); err != nil {
			return err
		}
	}
	return tx.Commit()
}
