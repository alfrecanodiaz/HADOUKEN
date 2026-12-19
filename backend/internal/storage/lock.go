package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ErrLockLost indica que la conexión sigue viva pero ya no tiene el lock.
var ErrLockLost = errors.New("se perdió el lock de los workers")

// WorkerLock es el permiso para correr las sincronizaciones. En Postgres es un
// advisory lock de sesión tomado sobre una conexión dedicada: si un día corren
// dos instancias (por ejemplo durante un deploy sin corte), solo una sincroniza
// y la otra queda en espera. Si la conexión se corta, Postgres suelta el lock
// solo y otra instancia lo puede tomar. En SQLite hay un único proceso, así que
// el permiso se concede siempre.
type WorkerLock struct {
	conn *sql.Conn
	name string
}

// TryWorkerLock intenta tomar el lock sin esperar. Devuelve ok = false si otra
// instancia ya lo tiene.
func (s *Store) TryWorkerLock(ctx context.Context, name string) (*WorkerLock, bool, error) {
	if s.dialect != Postgres {
		return &WorkerLock{name: name}, true, nil
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, false, err
	}
	var ok bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(hashtext($1))`, name).Scan(&ok); err != nil {
		conn.Close()
		return nil, false, err
	}
	if !ok {
		conn.Close()
		return nil, false, nil
	}
	return &WorkerLock{conn: conn, name: name}, true, nil
}

// Check confirma que la conexión que sostiene el lock sigue viva.
func (l *WorkerLock) Check(ctx context.Context) error {
	if l.conn == nil {
		return nil
	}
	var held bool
	err := l.conn.QueryRowContext(ctx, `
SELECT EXISTS (SELECT 1 FROM pg_locks
  WHERE locktype = 'advisory' AND pid = pg_backend_pid() AND granted
    AND objid = (hashtext($1)::bigint & 4294967295)::oid)`, l.name).Scan(&held)
	if err != nil {
		return err
	}
	if !held {
		return ErrLockLost
	}
	return nil
}

// Release suelta el lock y devuelve la conexión.
func (l *WorkerLock) Release() {
	if l.conn == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = l.conn.ExecContext(ctx, `SELECT pg_advisory_unlock(hashtext($1))`, l.name)
	_ = l.conn.Close()
	l.conn = nil
}
