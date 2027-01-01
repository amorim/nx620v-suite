package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// DataDB manages on-demand SQLite storage for Speedtest history in
// /data/nx-router/nx-data.db. Anatel sites are synced, decoded, and stored
// exclusively on the client (IndexedDB on Web, local SQLite on Android).
type DataDB struct {
	mu   sync.Mutex
	path string
	db   *sql.DB
}

func NewDataDB(path string) *DataDB {
	return &DataDB{path: path}
}

func (d *DataDB) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.db != nil {
		_ = d.db.Close()
		d.db = nil
	}
}

func (d *DataDB) openLocked(create bool) (*sql.DB, error) {
	if d.db != nil {
		return d.db, nil
	}
	if !create {
		if _, err := os.Stat(d.path); errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(d.path), 0o700); err != nil {
		return nil, err
	}
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)", filepath.ToSlash(d.path))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := d.migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	d.db = db
	return d.db, nil
}

func (d *DataDB) migrate(db *sql.DB) error {
	const schema = `
DROP TABLE IF EXISTS anatel_sites;
DROP TABLE IF EXISTS anatel_equipments;
DROP TABLE IF EXISTS anatel_meta;

CREATE TABLE IF NOT EXISTS speedtest_runs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	ts REAL NOT NULL,
	kind TEXT NOT NULL,
	dl_mbps REAL,
	ul_mbps REAL,
	ping_ms REAL,
	jitter_ms REAL,
	packet_loss REAL,
	dl_latency_ms REAL,
	ul_latency_ms REAL,
	iface TEXT DEFAULT '',
	server_id INTEGER,
	server_name TEXT DEFAULT '',
	server_location TEXT DEFAULT '',
	isp TEXT DEFAULT '',
	result_url TEXT DEFAULT '',
	note TEXT DEFAULT '',
	rf_summary TEXT DEFAULT '',
	result_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_speedtest_runs_ts ON speedtest_runs(ts DESC);
CREATE INDEX IF NOT EXISTS idx_speedtest_runs_kind ON speedtest_runs(kind, ts DESC);
`
	_, err := db.Exec(schema)
	return err
}

// --- Speedtest History SQLite methods ---

func (d *DataDB) AddSpeedtestRun(rec M) (M, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	db, err := d.openLocked(true)
	if err != nil {
		return nil, err
	}
	tsVal, ok := toFloat(rec["ts"])
	if !ok || tsVal <= 0 {
		tsVal = unixNow(time.Now())
	}
	kind := strings.ToLower(strings.TrimSpace(str(rec["kind"])))
	if kind != "wan" && kind != "lan" {
		kind = "wan"
	}
	note := str(rec["note"])
	if len(note) > 300 {
		note = note[:300]
	}
	rfSum := str(rec["rf_summary"])
	if len(rfSum) > 300 {
		rfSum = rfSum[:300]
	}
	resJSON := string(toJSON(rec["result"]))
	if resJSON == "null" {
		resJSON = "{}"
	}
	res, err := db.Exec(`INSERT INTO speedtest_runs (ts, kind, dl_mbps, ul_mbps, ping_ms, jitter_ms, packet_loss, dl_latency_ms, ul_latency_ms, iface, server_id, server_name, server_location, isp, result_url, note, rf_summary, result_json) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		tsVal, kind, rec["dl_mbps"], rec["ul_mbps"], rec["ping_ms"], rec["jitter_ms"], rec["packet_loss"],
		rec["dl_latency_ms"], rec["ul_latency_ms"], str(rec["iface"]), rec["server_id"], str(rec["server_name"]),
		str(rec["server_location"]), str(rec["isp"]), str(rec["result_url"]), note, rfSum, resJSON,
	)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return d.getSpeedtestRunLocked(db, id)
}

func scanSpeedtestRow(scan func(dest ...any) error) (M, error) {
	var (
		id                                                            int64
		ts                                                            float64
		kind, iface, srvName, srvLoc, isp, resURL, note, rfSum, resJS string
		dl, ul, ping, jitter, loss, dlLat, ulLat                      sql.NullFloat64
		srvID                                                         sql.NullInt64
	)
	if err := scan(&id, &ts, &kind, &dl, &ul, &ping, &jitter, &loss, &dlLat, &ulLat, &iface, &srvID, &srvName, &srvLoc, &isp, &resURL, &note, &rfSum, &resJS); err != nil {
		return nil, err
	}
	nf := func(v sql.NullFloat64) any {
		if v.Valid {
			return v.Float64
		}
		return nil
	}
	ni := func(v sql.NullInt64) any {
		if v.Valid {
			return v.Int64
		}
		return nil
	}
	resObj := M{}
	_ = json.Unmarshal([]byte(resJS), &resObj)
	return M{
		"id": id, "ts": ts, "kind": kind,
		"dl_mbps": nf(dl), "ul_mbps": nf(ul), "ping_ms": nf(ping), "jitter_ms": nf(jitter),
		"packet_loss": nf(loss), "dl_latency_ms": nf(dlLat), "ul_latency_ms": nf(ulLat),
		"iface": iface, "server_id": ni(srvID), "server_name": srvName, "server_location": srvLoc,
		"isp": isp, "result_url": resURL, "note": note, "rf_summary": rfSum, "result": resObj,
	}, nil
}

const stRunCols = `id, ts, kind, dl_mbps, ul_mbps, ping_ms, jitter_ms, packet_loss, dl_latency_ms, ul_latency_ms, iface, server_id, server_name, server_location, isp, result_url, note, rf_summary, result_json`

func (d *DataDB) getSpeedtestRunLocked(db *sql.DB, id int64) (M, error) {
	row := db.QueryRow(`SELECT `+stRunCols+` FROM speedtest_runs WHERE id = ?`, id)
	return scanSpeedtestRow(row.Scan)
}

func (d *DataDB) ListSpeedtestRuns(kind string, limit int) ([]M, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	db, err := d.openLocked(false)
	if err != nil || db == nil {
		return []M{}, err
	}
	limit = max(1, min(500, limit))
	if limit <= 0 {
		limit = 100
	}
	k := strings.ToLower(strings.TrimSpace(kind))
	var rows *sql.Rows
	if k == "wan" || k == "lan" {
		rows, err = db.Query(`SELECT `+stRunCols+` FROM speedtest_runs WHERE kind = ? ORDER BY ts DESC, id DESC LIMIT ?`, k, limit)
	} else {
		rows, err = db.Query(`SELECT `+stRunCols+` FROM speedtest_runs ORDER BY ts DESC, id DESC LIMIT ?`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []M{}
	for rows.Next() {
		if m, err := scanSpeedtestRow(rows.Scan); err == nil {
			out = append(out, m)
		}
	}
	return out, rows.Err()
}

func (d *DataDB) UpdateSpeedtestNote(id int64, note string) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	db, err := d.openLocked(false)
	if err != nil || db == nil {
		return false, err
	}
	if len(note) > 300 {
		note = note[:300]
	}
	res, err := db.Exec(`UPDATE speedtest_runs SET note = ? WHERE id = ?`, note, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (d *DataDB) DeleteSpeedtestRun(id int64) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	db, err := d.openLocked(false)
	if err != nil || db == nil {
		return false, err
	}
	res, err := db.Exec(`DELETE FROM speedtest_runs WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (d *DataDB) ClearSpeedtestRuns(kind string) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	db, err := d.openLocked(false)
	if err != nil || db == nil {
		return 0, err
	}
	k := strings.ToLower(strings.TrimSpace(kind))
	var res sql.Result
	if k == "wan" || k == "lan" {
		res, err = db.Exec(`DELETE FROM speedtest_runs WHERE kind = ?`, k)
	} else {
		res, err = db.Exec(`DELETE FROM speedtest_runs`)
	}
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}
