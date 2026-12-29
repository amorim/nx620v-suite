package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// DataDB manages on-demand SQLite storage for Anatel sites and Speedtest history
// in /data/nx-router/nx-data.db. It stays uncreated until the user saves a Speedtest
// run or triggers an Anatel sync, avoiding unnecessary UBIFS flash writes.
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
CREATE TABLE IF NOT EXISTS anatel_meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS anatel_equipments (
	anatel_id TEXT PRIMARY KEY,
	vendor TEXT,
	mimo TEXT,
	massive_mimo INTEGER DEFAULT 0,
	names_json TEXT DEFAULT '[]'
);
CREATE TABLE IF NOT EXISTS anatel_sites (
	station_id INTEGER PRIMARY KEY,
	uf TEXT NOT NULL,
	entity TEXT NOT NULL,
	city TEXT NOT NULL,
	address TEXT DEFAULT '',
	lat REAL NOT NULL,
	lon REAL NOT NULL,
	tech_mask INTEGER DEFAULT 0,
	has_massive_mimo INTEGER DEFAULT 0,
	bands_text TEXT DEFAULT '',
	vendors_text TEXT DEFAULT '',
	techs_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_anatel_uf ON anatel_sites(uf);
CREATE INDEX IF NOT EXISTS idx_anatel_latlon ON anatel_sites(lat, lon);
CREATE INDEX IF NOT EXISTS idx_anatel_entity ON anatel_sites(entity);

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

// --- Anatel SQLite methods ---

type anatelEqRow struct {
	ID      string
	Vendor  string
	MIMO    string
	Massive int
	NamesJS string
}

type anatelSiteRow struct {
	StationID  int64
	UF         string
	Entity     string
	City       string
	Address    string
	Lat        float64
	Lon        float64
	TechMask   int
	HasMassive int
	BandsText  string
	Vendors    string
	TechsJSON  string
}

func (d *DataDB) ReplaceAnatelData(eqs []anatelEqRow, sites []anatelSiteRow, meta map[string]string, ufsFilter []string) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	db, err := d.openLocked(true)
	if err != nil {
		return 0, err
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	if len(eqs) > 0 {
		if len(ufsFilter) == 0 {
			if _, err := tx.Exec(`DELETE FROM anatel_equipments`); err != nil {
				return 0, err
			}
		}
		stmt, err := tx.Prepare(`INSERT OR REPLACE INTO anatel_equipments(anatel_id, vendor, mimo, massive_mimo, names_json) VALUES (?,?,?,?,?)`)
		if err != nil {
			return 0, err
		}
		for _, eq := range eqs {
			if _, err := stmt.Exec(eq.ID, eq.Vendor, eq.MIMO, eq.Massive, eq.NamesJS); err != nil {
				stmt.Close()
				return 0, err
			}
		}
		stmt.Close()
	}

	if len(ufsFilter) > 0 {
		ph := make([]string, len(ufsFilter))
		args := make([]any, len(ufsFilter))
		for i, u := range ufsFilter {
			ph[i] = "?"
			args[i] = u
		}
		if _, err := tx.Exec(`DELETE FROM anatel_sites WHERE uf IN (`+strings.Join(ph, ",")+`)`, args...); err != nil {
			return 0, err
		}
	} else {
		if _, err := tx.Exec(`DELETE FROM anatel_sites`); err != nil {
			return 0, err
		}
	}

	stmt, err := tx.Prepare(`INSERT OR REPLACE INTO anatel_sites(station_id, uf, entity, city, address, lat, lon, tech_mask, has_massive_mimo, bands_text, vendors_text, techs_json) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return 0, err
	}
	for _, s := range sites {
		if _, err := stmt.Exec(s.StationID, s.UF, s.Entity, s.City, s.Address, s.Lat, s.Lon, s.TechMask, s.HasMassive, s.BandsText, s.Vendors, s.TechsJSON); err != nil {
			stmt.Close()
			return 0, err
		}
	}
	stmt.Close()

	for k, v := range meta {
		if _, err := tx.Exec(`INSERT OR REPLACE INTO anatel_meta(key, value) VALUES (?, ?)`, k, v); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(sites), nil
}

func (d *DataDB) AnatelStatus() M {
	empty := M{"meta": M{}, "total_sites": 0, "equipment_count": 0, "ufs": []M{}}
	d.mu.Lock()
	defer d.mu.Unlock()
	db, err := d.openLocked(false)
	if err != nil || db == nil {
		return empty
	}
	meta := M{}
	if rows, err := db.Query(`SELECT key, value FROM anatel_meta`); err == nil {
		for rows.Next() {
			var k, v string
			if rows.Scan(&k, &v) == nil {
				meta[k] = v
			}
		}
		rows.Close()
	}
	var total, eqCount int
	_ = db.QueryRow(`SELECT COUNT(*) FROM anatel_sites`).Scan(&total)
	_ = db.QueryRow(`SELECT COUNT(*) FROM anatel_equipments`).Scan(&eqCount)
	ufs := []M{}
	if rows, err := db.Query(`SELECT uf, COUNT(*) FROM anatel_sites GROUP BY uf ORDER BY uf`); err == nil {
		for rows.Next() {
			var u string
			var c int
			if rows.Scan(&u, &c) == nil {
				ufs = append(ufs, M{"uf": u, "count": c})
			}
		}
		rows.Close()
	}
	return M{"meta": meta, "total_sites": total, "equipment_count": eqCount, "ufs": ufs}
}

type anatelQuery struct {
	South, North, West, East *float64
	UF, Operator, Tech, Band string
	MassiveMIMO              bool
	Search                   string
	Limit                    int
	RefLat, RefLon           *float64
}

func escapeSQLiteLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

var reBandNums = regexp.MustCompile(`\d+`)

func (d *DataDB) QueryAnatelSites(q anatelQuery) ([]M, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	db, err := d.openLocked(false)
	if err != nil {
		return nil, err
	}
	if db == nil {
		return []M{}, nil
	}
	limit := max(1, min(2000, q.Limit))
	if q.Limit <= 0 {
		limit = 800
	}
	clauses := []string{"1=1"}
	args := []any{}

	if q.South != nil && q.North != nil && q.West != nil && q.East != nil {
		clauses = append(clauses, "lat BETWEEN ? AND ? AND lon BETWEEN ? AND ?")
		args = append(args, *q.South, *q.North, *q.West, *q.East)
	}
	if uf := strings.ToUpper(strings.TrimSpace(q.UF)); uf != "" {
		clauses = append(clauses, "uf = ?")
		args = append(args, uf)
	}
	if op := strings.ToUpper(strings.TrimSpace(q.Operator)); op != "" {
		clauses = append(clauses, `UPPER(entity) LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeSQLiteLike(op)+"%")
	}
	if tech := strings.ToUpper(strings.TrimSpace(q.Tech)); tech != "" {
		bitMap := map[string]int{"NR": 1, "5G": 1, "LTE": 2, "4G": 2, "WCDMA": 4, "3G": 4, "GSM": 8, "2G": 8}
		if b := bitMap[tech]; b != 0 {
			clauses = append(clauses, "(tech_mask & ?) != 0")
			args = append(args, b)
		}
	}
	if band := strings.TrimSpace(q.Band); band != "" {
		nums := reBandNums.FindAllString(band, -1)
		if len(nums) > 0 {
			seen := map[string]bool{}
			var subs []string
			for _, bn := range nums {
				if seen[bn] {
					continue
				}
				seen[bn] = true
				subs = append(subs, `((' ' || UPPER(bands_text) || ' ') LIKE ? ESCAPE '\' OR (' ' || UPPER(bands_text) || ' ') LIKE ? ESCAPE '\' OR (' ' || UPPER(bands_text) || ' ') LIKE ? ESCAPE '\' OR (' ' || UPPER(bands_text) || ' ') LIKE ? ESCAPE '\')`)
				args = append(args, "% "+bn+" %", "% B"+bn+" %", "% N"+bn+" %", "% W"+bn+" %")
			}
			clauses = append(clauses, "("+strings.Join(subs, " OR ")+")")
		} else {
			clauses = append(clauses, `UPPER(bands_text) LIKE ? ESCAPE '\'`)
			args = append(args, "%"+escapeSQLiteLike(strings.ToUpper(band))+"%")
		}
	}
	if q.MassiveMIMO {
		clauses = append(clauses, "has_massive_mimo = 1")
	}
	if s := strings.TrimSpace(q.Search); s != "" {
		su := escapeSQLiteLike(strings.ToUpper(s))
		if isDigits(s) && len(s) <= 18 {
			var sid int64
			fmt.Sscanf(s, "%d", &sid)
			clauses = append(clauses, `(station_id = ? OR UPPER(city) LIKE ? ESCAPE '\' OR UPPER(address) LIKE ? ESCAPE '\' OR UPPER(entity) LIKE ? ESCAPE '\')`)
			args = append(args, sid, "%"+su+"%", "%"+su+"%", "%"+su+"%")
		} else {
			clauses = append(clauses, `(UPPER(city) LIKE ? ESCAPE '\' OR UPPER(address) LIKE ? ESCAPE '\' OR UPPER(entity) LIKE ? ESCAPE '\')`)
			args = append(args, "%"+su+"%", "%"+su+"%", "%"+su+"%")
		}
	}
	orderSQL := ""
	if q.RefLat != nil && q.RefLon != nil {
		orderSQL = " ORDER BY ((lat - ?) * (lat - ?) + (lon - ?) * (lon - ?)) ASC"
		args = append(args, *q.RefLat, *q.RefLat, *q.RefLon, *q.RefLon)
	}
	query := `SELECT station_id, uf, entity, city, address, lat, lon, tech_mask, has_massive_mimo, bands_text, vendors_text, techs_json FROM anatel_sites WHERE ` + strings.Join(clauses, " AND ") + orderSQL + ` LIMIT ?`
	args = append(args, limit)

	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []M{}
	for rows.Next() {
		var r anatelSiteRow
		if err := rows.Scan(&r.StationID, &r.UF, &r.Entity, &r.City, &r.Address, &r.Lat, &r.Lon, &r.TechMask, &r.HasMassive, &r.BandsText, &r.Vendors, &r.TechsJSON); err != nil {
			continue
		}
		var techs []any
		_ = json.Unmarshal([]byte(r.TechsJSON), &techs)
		if techs == nil {
			techs = []any{}
		}
		out = append(out, M{
			"station_id": r.StationID, "uf": r.UF, "entity": r.Entity, "city": r.City, "address": r.Address,
			"lat": r.Lat, "lon": r.Lon, "tech_mask": r.TechMask, "has_massive_mimo": r.HasMassive,
			"bands_text": r.BandsText, "vendors_text": r.Vendors, "techs": techs,
		})
	}
	return out, rows.Err()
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
