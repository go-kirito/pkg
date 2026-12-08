/**
 * @Author : nopsky
 * @Email : cnnopsky@gmail.com
 * @Date : 2021/3/11 15:25
 */
package zdb

import (
	"database/sql"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type DB struct {
	name string
	orm  *gorm.DB
	//executed 上一条语句已经执行完：下一条语句开始前要重置，条件不会被下一条继承
	executed bool
	//counted 上一条语句是 Count：条件留给下一条语句（先计数再分页的写法靠它），只清错误
	counted bool
}

func newDB(name string, orm *gorm.DB) *DB {
	return &DB{
		name: name,
		orm:  orm,
	}
}

func (db *DB) AutoMigrate(value ...interface{}) error {
	return db.orm.AutoMigrate(value...)
}

// reset 丢掉句柄上已有的条件、目标与错误，下一条语句从干净的状态开始（连接与 ctx 保留）
func (db *DB) reset() {
	s := db.orm.Statement

	db.orm = db.orm.Session(&gorm.Session{NewDB: true})
	db.orm.Statement = &gorm.Statement{
		DB:        db.orm,
		ConnPool:  s.ConnPool,
		Context:   s.Context,
		Clauses:   map[string]clause.Clause{},
		Vars:      make([]interface{}, 0, 8),
		SkipHooks: s.SkipHooks,
	}
	db.orm.Error = nil
	db.executed = false
	db.counted = false
}

// stmt 下一条语句的起点：上一条语句执行完后先重置，它的条件不会被这一条继承。
// 上一条是 Count 时条件原样保留——先计数再分页是既有写法，不能要求调用方改代码；只把它的错误清掉
func (db *DB) stmt() *gorm.DB {
	if db.counted {
		db.counted = false
		db.orm.Error = nil
	}

	if db.executed {
		db.reset()
	}

	return db.orm
}

func (db *DB) Model(value interface{}) *DB {
	db.orm = db.stmt().Model(value)
	return db
}

func (db *DB) Table(name string, args ...interface{}) *DB {
	db.orm = db.stmt().Table(name, args...)
	return db
}

func (db *DB) Select(query interface{}, args ...interface{}) *DB {
	db.orm = db.stmt().Select(query, args...)
	return db
}

func (db *DB) Distinct(args ...interface{}) *DB {
	db.orm = db.stmt().Distinct(args...)
	return db
}

func (db *DB) Omit(columns ...string) *DB {
	db.orm = db.stmt().Omit(columns...)
	return db
}

func (db *DB) Where(query interface{}, args ...interface{}) *DB {
	db.orm = db.stmt().Where(query, args...)
	return db
}

func (db *DB) Not(query interface{}, args ...interface{}) *DB {
	db.orm = db.stmt().Not(query, args...)
	return db
}

func (db *DB) Or(query interface{}, args ...interface{}) *DB {
	db.orm = db.stmt().Or(query, args...)
	return db
}

func (db *DB) Joins(query string, args ...interface{}) *DB {
	db.orm = db.stmt().Joins(query, args...)
	return db
}

func (db *DB) GroupBy(name string) *DB {
	db.orm = db.stmt().Group(name)
	return db
}

func (db *DB) Having(query interface{}, args ...interface{}) *DB {
	db.orm = db.stmt().Having(query, args...)
	return db
}

func (db *DB) OrderBy(value interface{}) *DB {
	db.orm = db.stmt().Order(value)
	return db
}

func (db *DB) Limit(limit int) *DB {
	db.orm = db.stmt().Limit(limit)
	return db
}

func (db *DB) Offset(offset int) *DB {
	db.orm = db.stmt().Offset(offset)
	return db
}

func (db *DB) Scopes(funcs ...func(*DB) *DB) *DB {
	for _, f := range funcs {
		db = f(db)
	}
	return db
}

func (db *DB) Raw(sql string, values ...interface{}) *DB {
	db.orm = db.stmt().Raw(sql, values...)
	return db
}

func (db *DB) Create(value interface{}) (tx *DB) {
	db.orm = db.stmt().Create(value)
	db.executed = true
	return db
}

func (db *DB) Save(value interface{}) (tx *DB) {
	db.orm = db.stmt().Save(value)
	db.executed = true
	return db
}

func (db *DB) First(dest interface{}, conds ...interface{}) *DB {
	db.orm = db.stmt().First(dest, conds...)
	db.executed = true
	return db
}

func (db *DB) Take(dest interface{}, conds ...interface{}) *DB {
	db.orm = db.stmt().Take(dest, conds...)
	db.executed = true
	return db
}

func (db *DB) Last(dest interface{}, conds ...interface{}) *DB {
	db.orm = db.stmt().Last(dest, conds...)
	db.executed = true
	return db
}

func (db *DB) Find(dest interface{}, conds ...interface{}) *DB {
	db.orm = db.stmt().Find(dest, conds...)
	db.executed = true
	return db
}

func (db *DB) FirstOrCreate(dest interface{}, conds ...interface{}) *DB {
	db.orm = db.stmt().FirstOrCreate(dest, conds...)
	db.executed = true
	return db
}

func (db *DB) Update(column string, value interface{}) *DB {
	db.orm = db.stmt().Update(column, value)
	db.executed = true
	return db
}

func (db *DB) Updates(values interface{}) *DB {
	db.orm = db.stmt().Updates(values)
	db.executed = true
	return db
}

func (db *DB) UpdateColumn(column string, value interface{}) *DB {
	db.orm = db.stmt().UpdateColumn(column, value)
	db.executed = true
	return db
}

func (db *DB) UpdateColumns(values interface{}) *DB {
	db.orm = db.stmt().UpdateColumns(values)
	db.executed = true
	return db
}

func (db *DB) Delete(value interface{}, conds ...interface{}) *DB {
	db.orm = db.stmt().Delete(value, conds...)
	db.executed = true
	return db
}

func (db *DB) Count(count *int64) *DB {
	db.orm = db.stmt().Count(count)
	db.counted = true
	return db
}

func (db *DB) Pluck(column string, dest interface{}) *DB {
	db.orm = db.stmt().Pluck(column, dest)
	db.executed = true
	return db
}

func (db *DB) Exec(sql string, values ...interface{}) *DB {
	db.orm = db.stmt().Exec(sql, values...)
	db.executed = true
	return db
}

func (db *DB) Begin(opts ...*sql.TxOptions) *DB {
	db.reset()
	db.orm = db.orm.Begin(opts...)
	return db
}

func (db *DB) Commit() *DB {
	//提交只报告提交本身的结果：句柄上残留的语句错误要么已经被闭包处理过，要么本来就不该由提交来报
	db.reset()
	db.orm = db.orm.Commit()
	return db
}

func (db *DB) Rollback() *DB {
	db.reset()
	db.orm = db.orm.Rollback()
	return db
}

func (db *DB) Error() error {
	if db.orm.Error == gorm.ErrRecordNotFound {
		return ErrRecordNotFound
	}
	return db.orm.Error
}

func (db *DB) RowsAffected() int64 {
	return db.orm.RowsAffected
}
