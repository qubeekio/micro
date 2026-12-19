package store

import (
	"database/sql"
	"strings"

	driver "github.com/go-sql-driver/mysql"
	"github.com/qubeekio/micro/internal/core"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func connector(name, dsn string) (gorm.Dialector, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, core.ErrInvalid
	}
	switch name {
	case "sqlite":
		return sqlite.Open(dsn), nil
	case "postgres":
		return postgres.Open(dsn), nil
	case "mysql", "mariadb":
		cfg, err := driver.ParseDSN(dsn)
		if err != nil || cfg.DBName == "" {
			return nil, core.ErrInvalid
		}
		cfg.ParseTime = true
		return mysql.New(mysql.Config{DSNConfig: cfg}), nil
	default:
		return nil, core.ErrInvalid
	}
}

// MariaDB uses the MySQL dialector, including its server version detection.
type dialect string

func dialectOf(db *gorm.DB) dialect { return dialect(db.Dialector.Name()) }

func (d dialect) migrate(db *gorm.DB) error {
	if d == "mysql" {
		db = db.Set("gorm:table_options", "ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin")
	}
	return db.AutoMigrate(&contentHead{}, &contentRevision{}, &contentKey{}, &contentManifest{})
}

func (d dialect) migrateRelations(db *gorm.DB) error {
	if d == "mysql" {
		db = db.Set("gorm:table_options", "ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin")
	}
	return db.AutoMigrate(&contentRelation{})
}

func (d dialect) migrateOutbox(db *gorm.DB) error {
	if d == "mysql" {
		db = db.Set("gorm:table_options", "ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin")
	}
	if err := db.AutoMigrate(&outboxClock{}, &outboxSubscriber{}, &outboxDelivery{}); err != nil {
		return err
	}
	// A 1.0 writer always deletes a mismatched manifest before replacing it.
	// Pin enabled collections even when a legacy binary is restarted. SQLite
	// connections may disable foreign keys, so enforce this with a trigger there.
	switch d {
	case "sqlite":
		return db.Exec(`CREATE TRIGGER IF NOT EXISTS protect_outbox_manifests BEFORE DELETE ON content_manifests
 WHEN EXISTS (SELECT 1 FROM content_manifests WHERE collection=':outbox')
 BEGIN SELECT RAISE(ABORT,'outbox requires an upgraded writer'); END`).Error
	case "mysql":
		return db.Exec(`CREATE TABLE IF NOT EXISTS outbox_bindings (collection VARCHAR(191) PRIMARY KEY, FOREIGN KEY (collection) REFERENCES content_manifests(collection) ON DELETE RESTRICT) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`).Error
	default:
		return db.Exec(`CREATE TABLE IF NOT EXISTS outbox_bindings (collection TEXT PRIMARY KEY REFERENCES content_manifests(collection) ON DELETE RESTRICT)`).Error
	}
}

func (d dialect) lockSchema(tx *gorm.DB) error {
	switch d {
	case "postgres":
		return tx.Exec("LOCK TABLE content_heads IN SHARE ROW EXCLUSIVE MODE").Error
	case "mysql":
		return nil // synchronize per collection via manifestLock
	default:
		return tx.Exec("UPDATE content_heads SET head=head WHERE 1=0").Error
	}
}

// Acquire a shared manifest lock before touching any head, or an exclusive
// lock for a rebuild. LOCK TABLES would implicitly commit on MySQL.
func (d dialect) manifestLock(tx *gorm.DB, exclusive bool) *gorm.DB {
	if d != "mysql" {
		return tx
	}
	strength := "SHARE"
	if exclusive {
		strength = "UPDATE"
	}
	return tx.Clauses(clause.Locking{Strength: strength})
}

// InnoDB holds a manifest row lock through each write. Other engines
// synchronize on the heads table, so they must advance the head first.
func (d dialect) lockManifestFirst() bool { return d == "mysql" }

func (d dialect) pageOptions() *sql.TxOptions {
	if d == "sqlite" {
		return nil // SQLite keeps the snapshot from the first read until commit.
	}
	return &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}
}

func (d dialect) writeOptions() *sql.TxOptions {
	// Avoid InnoDB gap locks on concurrent, unrelated key reservations.
	if d == "mysql" {
		return &sql.TxOptions{Isolation: sql.LevelReadCommitted}
	}
	return nil
}

func (d dialect) languageList(from string, public bool) string {
	agg := "group_concat(a.locale)"
	if d == "postgres" {
		agg = "string_agg(a.locale, ',')"
	}
	query := "(SELECT " + agg + " FROM " + from + " WHERE a.original_id=h.id"
	if public {
		query += " AND a.live>0"
	}
	list := "COALESCE(" + query + "), '')"
	if d == "mysql" {
		return "CONCAT(',', " + list + ", ',')"
	}
	return "',' || " + list + " || ','"
}

// column is chosen by the store. User-selected keys always remain parameters.
func (d dialect) order(column, key string, integer, desc bool) clause.OrderBy {
	expr := "json_extract(" + column + ", ?)"
	arg := "$." + key
	switch d {
	case "postgres":
		expr = "(" + column + "::json ->> CAST(? AS text))"
		arg = key
		if integer {
			expr = "CAST(" + expr + " AS bigint)"
		} else {
			expr += ` COLLATE "C"`
		}
	case "mysql":
		// Check the JSON type before unquoting: JSON null would cast to zero,
		// while the string "null" is a legitimate sort value.
		expr = "CASE WHEN JSON_TYPE(" + expr + ") = 'NULL' THEN NULL ELSE JSON_UNQUOTE(" + expr + ") END"
		if integer {
			expr = "CAST(" + expr + " AS SIGNED)"
		} else {
			expr = "CAST(" + expr + " AS BINARY)"
		}
	}
	direction := ""
	if desc {
		direction = " DESC"
	}
	if d == "mysql" {
		return clause.OrderBy{Expression: gorm.Expr(expr+" IS NULL, "+expr+direction+", h.id", arg, arg, arg, arg)}
	}
	return clause.OrderBy{Expression: gorm.Expr(expr+direction+" NULLS LAST, h.id", arg)}
}
