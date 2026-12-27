package store

import "time"

func (db *DB) SessionRevoked(hash string) (bool, error) {
	var count int
	err := db.Reader().QueryRow(`SELECT count(*) FROM revoked_sessions WHERE token_hash=? AND expires_at>?`, hash, time.Now().Unix()).Scan(&count)
	return count > 0, err
}

func (db *DB) RevokeSession(hash string, expires int64) error {
	_, err := db.SQL.Exec(`INSERT INTO revoked_sessions(token_hash,expires_at) VALUES (?,?) ON CONFLICT(token_hash) DO UPDATE SET expires_at=excluded.expires_at`, hash, expires)
	if err == nil {
		err = db.PruneExpiredRevokedSessions()
	}
	return err
}

func (db *DB) PruneExpiredRevokedSessions() error {
	_, err := db.SQL.Exec(`DELETE FROM revoked_sessions WHERE expires_at<=?`, time.Now().Unix())
	return err
}
