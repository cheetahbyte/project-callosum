package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

const (
	conversations = 50
	messages      = 200
	conversation  = 7
	bodyBytes     = 512
	recentCount   = 50
	readSamples   = 250
	insertSamples = 120
	recentSQL     = `SELECT seq, body FROM message WHERE conversation_id = ? ORDER BY seq DESC LIMIT ?`
	insertSQL     = `INSERT INTO message(conversation_id, seq, body) VALUES (?, ?, ?)`
)

func check(err error) {
	if err != nil {
		panic(err)
	}
}

func equal[T comparable](got, want T) {
	if got != want {
		panic(fmt.Sprintf("got %v, want %v", got, want))
	}
}

func value[T any](db *sql.DB, query string, args ...any) T {
	var v T
	check(db.QueryRow(query, args...).Scan(&v))
	return v
}

func open(path string) *sql.DB {
	db, err := sql.Open(driver, path)
	check(err)
	db.SetMaxOpenConns(1)
	return db
}

func exec(db *sql.DB, query string) {
	_, err := db.Exec(query)
	check(err)
}

func configure(db *sql.DB) {
	equal(value[string](db, `PRAGMA journal_mode=WAL`), "wal")
	exec(db, `PRAGMA synchronous=FULL`)
	exec(db, `PRAGMA fullfsync=ON`)
	exec(db, `PRAGMA checkpoint_fullfsync=ON`)
	exec(db, `PRAGMA wal_autocheckpoint=0`)
	equal(value[int](db, `PRAGMA synchronous`), 2)
	equal(value[int](db, `PRAGMA fullfsync`), 1)
	equal(value[int](db, `PRAGMA checkpoint_fullfsync`), 1)
	equal(value[int](db, `PRAGMA wal_autocheckpoint`), 0)
	equal(value[int](db, `PRAGMA page_size`), 4096)
}

func checkpoint(db *sql.DB) {
	var busy, log, done int
	check(db.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &log, &done))
	equal(busy, 0)
}

func body(prefix string) string {
	return strings.Repeat("synthetic message ", 32)[:bodyBytes-len(prefix)-1] + " " + prefix
}

func seed(db *sql.DB) {
	// Set page size before switching to WAL, which freezes it.
	exec(db, `PRAGMA page_size=4096`)
	configure(db)
	exec(db, `CREATE TABLE message(id INTEGER PRIMARY KEY, conversation_id INTEGER NOT NULL, seq INTEGER NOT NULL, body TEXT NOT NULL)`)
	exec(db, `CREATE UNIQUE INDEX message_recent ON message(conversation_id, seq)`)
	exec(db, `CREATE VIRTUAL TABLE message_fts USING fts5(body, content='message', content_rowid='id', tokenize='unicode61')`)
	exec(db, `CREATE TRIGGER message_ai AFTER INSERT ON message BEGIN
		INSERT INTO message_fts(rowid, body) VALUES (new.id, new.body);
	END`)
	tx, err := db.Begin()
	check(err)
	stmt, err := tx.Prepare(insertSQL)
	check(err)
	normal, marker := body("fixture"), body("benchneedle")
	for seq := 1; seq <= messages; seq++ {
		for c := 1; c <= conversations; c++ {
			text := normal
			if seq == messages && c == conversation {
				text = marker
			}
			_, err := stmt.Exec(c, seq, text)
			check(err)
		}
	}
	check(stmt.Close())
	check(tx.Commit())
	checkpoint(db)
}

func verifyFTS(db *sql.DB) {
	equal(value[int](db, `SELECT rowid FROM message_fts WHERE message_fts MATCH 'benchneedle'`), (messages-1)*conversations+conversation)
	equal(value[int](db, `SELECT count(*) FROM message_fts WHERE message_fts MATCH 'benchnotfound'`), 0)
}

func load(stmt *sql.Stmt) {
	rows, err := stmt.Query(conversation, recentCount)
	check(err)
	n := 0
	for rows.Next() {
		var seq int
		var text string
		check(rows.Scan(&seq, &text))
		equal(seq, messages-n)
		equal(len(text), bodyBytes)
		n++
	}
	check(rows.Err())
	check(rows.Close())
	equal(n, recentCount)
}

func startup(path string) int64 {
	start := time.Now()
	db := open(path)
	var seq int
	var text string
	check(db.QueryRow(recentSQL, conversation, 1).Scan(&seq, &text))
	ns := time.Since(start).Nanoseconds()
	equal(seq, messages)
	equal(text, body("benchneedle"))
	check(db.Close())
	return ns
}

func measure(path string) any {
	db := open(path)
	configure(db)
	version := value[string](db, `SELECT sqlite_version()`)
	verifyFTS(db)
	stmt, err := db.Prepare(recentSQL)
	check(err)
	for range 20 {
		load(stmt)
	}
	reads := make([]int64, readSamples)
	for i := range reads {
		start := time.Now()
		load(stmt)
		reads[i] = time.Since(start).Nanoseconds()
	}
	check(stmt.Close())

	text := body("benchcommit")
	insert := func(seq int) {
		tx, err := db.Begin()
		check(err)
		_, err = tx.Exec(insertSQL, conversation, seq, text)
		check(err)
		check(tx.Commit())
	}
	const warmInserts = 5
	for i := range warmInserts {
		insert(messages + 1 + i)
	}
	writes := make([]int64, insertSamples)
	for i := range writes {
		start := time.Now()
		insert(messages + 1 + warmInserts + i)
		writes[i] = time.Since(start).Nanoseconds()
	}
	checkpoint(db)
	check(db.Close())

	db = open(path)
	equal(value[int](db, `SELECT count(*) FROM message_fts WHERE message_fts MATCH 'benchcommit'`), warmInserts+insertSamples)
	equal(value[string](db, `SELECT body FROM message WHERE conversation_id = ? AND seq = ?`, conversation, messages+warmInserts+insertSamples), text)
	check(db.Close())
	return struct {
		SQLite string  `json:"sqlite"`
		Reads  []int64 `json:"read_ns"`
		Writes []int64 `json:"write_ns"`
	}{version, reads, writes}
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: bench {seed|startup|measure} database")
		os.Exit(2)
	}
	mode, path := os.Args[1], os.Args[2]
	switch mode {
	case "seed":
		db := open(path)
		seed(db)
		check(db.Close())
	case "startup":
		check(json.NewEncoder(os.Stdout).Encode(startup(path)))
	case "measure":
		check(json.NewEncoder(os.Stdout).Encode(measure(path)))
	default:
		panic("unknown mode: " + mode)
	}
}
