package store

import (
	"database/sql"
	"errors"
	"time"

	"spotkeeper/internal/model"
)

// MonitorLogKeep is how many monitor log lines are kept.
const MonitorLogKeep = 2000

// AddMonitorEvent appends a monitor log line; a repeat of the latest line (same
// level and text) only bumps its count and time.
func (s *Store) AddMonitorEvent(at time.Time, level, text string) error {
	ts := at.UTC().Format(time.RFC3339Nano)
	var id int64
	var lvl, txt string
	err := s.db.QueryRow(`SELECT id,level,text FROM monitor_events ORDER BY id DESC LIMIT 1`).Scan(&id, &lvl, &txt)
	switch {
	case err == nil && lvl == level && txt == text:
		_, err = s.db.Exec(`UPDATE monitor_events SET count=count+1, last_at=? WHERE id=?`, ts, id)
		return err
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return err
	}
	res, err := s.db.Exec(`INSERT INTO monitor_events(at,last_at,count,level,text) VALUES(?,?,1,?,?)`, ts, ts, level, text)
	if err != nil {
		return err
	}
	if id, err = res.LastInsertId(); err == nil && id%50 == 0 {
		_, err = s.db.Exec(`DELETE FROM monitor_events WHERE id <= ?`, id-MonitorLogKeep)
	}
	return err
}

// ListMonitorEvents returns the newest monitor log lines first.
func (s *Store) ListMonitorEvents(limit int) ([]model.MonitorEvent, error) {
	rows, err := s.db.Query(`SELECT at,last_at,count,level,text FROM monitor_events ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.MonitorEvent
	for rows.Next() {
		var e model.MonitorEvent
		var at, last string
		if err := rows.Scan(&at, &last, &e.Count, &e.Level, &e.Text); err != nil {
			return nil, err
		}
		e.At, _ = time.Parse(time.RFC3339Nano, at)
		e.LastAt, _ = time.Parse(time.RFC3339Nano, last)
		out = append(out, e)
	}
	return out, rows.Err()
}
