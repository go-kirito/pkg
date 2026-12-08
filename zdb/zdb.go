/**
 * @Author : nopsky
 * @Email : cnnopsky@gmail.com
 * @Date : 2021/3/11 17:14
 */
package zdb

import (
	"context"
	"database/sql"
	"sync"

	"gorm.io/gorm/clause"

	"github.com/go-kirito/pkg/zlog"

	"gorm.io/gorm"
)

var dm *dbManager

var tm *txManager

var mu sync.RWMutex

var autoMigrate []interface{}

type funcType func(ctx context.Context) (interface{}, error)

// 初始化数据库
func InitMySQL() {
	//初始化数据库管理
	dm = newDBManager()
	//初始化事务管理
	tm = newTxManager()
}

func NewOrm(ctx context.Context, dbName ...string) (db *DB) {

	name := "default"

	if len(dbName) > 0 {
		name = dbName[0]
	}

	tc, ok := ctx.(*TxContext)

	if !ok {
		db = dm.getDB(name)

		if db == nil {
			zlog.Panicf("数据库 `%s` 连接不存在", name)
		}

		//语句带调用方的 ctx：超时或取消会让 SQL 失败
		db.orm = db.orm.WithContext(ctx)

		return
	}

	txId := tc.getTxId()

	//TODO 并发问题
	mu.Lock()
	defer mu.Unlock()
	db = tm.getDB(name, txId)

	if db != nil {
		//事务里的下一条语句从干净的状态开始：条件不继承，上一条语句的错误不残留
		db.reset()
		return db
	}

	//有事务id，但是没有绑定的db，说明还未开启事务
	db = dm.getDB(name)
	if db == nil {
		zlog.Panicf("数据库 `%s` 连接不存在", name)
		return
	}

	opts := tc.getSQLOpts()

	//事务绑定开启它的 ctx：ctx 超时或取消时，database/sql 会回滚事务，提交也会失败
	tx := db.orm.WithContext(tc.getContext()).Begin(opts...)
	db.orm = tx

	if tx.Error != nil {
		if ctxDone(tc.getContext()) {
			//ctx 已经结束：不 panic，让后面的语句通过 Error() 把原因报出去
			return
		}

		zlog.Panic("开启事务失败:" + tx.Error.Error())
	}

	tm.addDB(name, txId, db)

	return
}

func Transaction(ctx context.Context, fn funcType, opts ...*sql.TxOptions) (resp interface{}, err error) {
	panicked := true

	//处理嵌套事务的问题
	tc, ok := ctx.(*TxContext)
	if !ok {
		//生成事务的context
		tc = tm.BeginTx(ctx, opts...)
	}

	defer func() {
		if panicked || err != nil {
			//回滚当前context下的事务
			tm.Rollback(tc)
		}
	}()

	resp, err = fn(tc)

	if err == nil {
		//提交当前context的事务
		err = tm.Commit(tc)
	}

	panicked = false

	return
}

func RegisterAutoMigrate(value interface{}) {
	autoMigrate = append(autoMigrate, value)
}

func AutoMigrate() {
	if len(autoMigrate) > 0 {
		db := NewOrm(context.Background())
		db.AutoMigrate(autoMigrate...)
	}
}

func Expr(expr string, args ...interface{}) clause.Expr {
	return gorm.Expr(expr, args...)
}

// ctxDone ctx 是否已经超时或取消（nil 视为未结束）
func ctxDone(ctx context.Context) bool {
	if ctx == nil {
		return false
	}

	select {
	case <-ctx.Done():
		return true
	default:
		return false
	}
}
