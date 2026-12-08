/**
 * zdb 事务提交的真实库用例。
 * 连接串取自环境变量 ZDB_TEST_DSN（MySQL），未设置时整组跳过；
 * 不依赖 zconfig，直接把包级单例 dm / tm 指向用例库。
 */
package zdb

import (
	"context"
	"errors"
	"os"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// testTable 用例专属表名：运行前必须不存在，每个用例结束时整表删除，不碰库里的其它表
const testTable = "zdb_txn_test_tmp"

type testRow struct {
	ID int64 `gorm:"column:id;primaryKey"` // 主键
	V  int64 `gorm:"column:v"`             // 数值列
}

func (testRow) TableName() string { return testTable }

// openTestDB 打开真实库并把 dm / tm 指向它；返回的 engine 只用于绕过 zdb 核对落库结果
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	dsn := os.Getenv("ZDB_TEST_DSN")
	if dsn == "" {
		t.Skip("未设置 ZDB_TEST_DSN，跳过真实库用例")
	}

	engine, err := gorm.Open(mysql.Open(dsn), &gorm.Config{
		NamingStrategy: schema.NamingStrategy{SingularTable: true},
	})
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}

	pool, err := engine.DB()
	if err != nil {
		t.Fatalf("取连接池失败: %v", err)
	}
	pool.SetMaxOpenConns(8)
	pool.SetMaxIdleConns(8)

	var n int64
	if err := engine.Raw("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?", testTable).Scan(&n).Error; err != nil || n != 0 {
		t.Fatalf("用例表已存在或查询失败（count=%d err=%v），先人工确认再运行", n, err)
	}
	if err := engine.Exec("CREATE TABLE " + testTable + " (id BIGINT PRIMARY KEY COMMENT '主键', v BIGINT NOT NULL DEFAULT 0 COMMENT '数值') ENGINE=InnoDB").Error; err != nil {
		t.Fatalf("建用例表失败: %v", err)
	}

	t.Cleanup(func() {
		if err := engine.Exec("DROP TABLE IF EXISTS " + testTable).Error; err != nil {
			t.Errorf("删用例表失败: %v", err)
		}
		_ = pool.Close()
	})

	dm = &dbManager{opts: map[string]*Options{}, dbs: map[string]*gorm.DB{"default": engine}}
	tm = newTxManager()
	return engine
}

// countRows 绕过 zdb 数某一行有没有落库
func countRows(t *testing.T, engine *gorm.DB, id int64) int64 {
	t.Helper()
	var n int64
	if err := engine.Table(testTable).Where("id = ?", id).Count(&n).Error; err != nil {
		t.Fatalf("统计失败: %v", err)
	}
	return n
}

// readValue 绕过 zdb 读数值列
func readValue(t *testing.T, engine *gorm.DB, id int64) int64 {
	t.Helper()
	var v int64
	if err := engine.Table(testTable).Select("v").Where("id = ?", id).Scan(&v).Error; err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	return v
}

// 闭包成功返回时，提交不应把闭包里已处理的「未命中」当成提交失败（事务实际已经提交）
func TestTransaction_CommitIgnoresHandledStatementError(t *testing.T) {
	engine := openTestDB(t)

	_, err := Transaction(context.Background(), func(ctx context.Context) (interface{}, error) {
		if e := NewOrm(ctx).Exec("INSERT INTO " + testTable + " (id, v) VALUES (1, 1)").Error(); e != nil {
			return nil, e
		}
		var row testRow
		// 未命中：业务上允许，错误在这里处理掉，不向上传
		if e := NewOrm(ctx).Where("id = ?", 999).First(&row).Error(); e != nil && !errors.Is(e, ErrRecordNotFound) {
			return nil, e
		}
		return nil, nil
	})

	if err != nil {
		t.Fatalf("闭包已成功返回，提交不应报错：%v", err)
	}
	if n := countRows(t, engine, 1); n != 1 {
		t.Fatalf("写入应已提交，实际行数 %d", n)
	}
}

// 行为说明：提交只报告提交本身的结果。闭包没检查的语句错误不会被提交「顺带」报出来，
// 所以事务里每条语句都要自己检查 Error()——这条用例把语义钉住，要改语义时请有意识地改它
func TestTransaction_UncheckedStatementErrorIsNotReportedByCommit(t *testing.T) {
	engine := openTestDB(t)

	if err := engine.Exec("INSERT INTO " + testTable + " (id, v) VALUES (9, 9)").Error; err != nil {
		t.Fatalf("准备数据失败: %v", err)
	}

	_, err := Transaction(context.Background(), func(ctx context.Context) (interface{}, error) {
		if e := NewOrm(ctx).Exec("UPDATE " + testTable + " SET v = 10 WHERE id = 9").Error(); e != nil {
			return nil, e
		}
		// 重复主键：这条语句会失败，但错误没被检查
		_ = NewOrm(ctx).Exec("INSERT INTO " + testTable + " (id, v) VALUES (9, 9)")
		return nil, nil
	})

	if err != nil {
		t.Fatalf("提交本身成功，不应报错：%v", err)
	}
	if v := readValue(t, engine, 9); v != 10 {
		t.Fatalf("前一条 UPDATE 应已提交（v=10），实际 %d", v)
	}
}

// 闭包返回错误时照常回滚（回归：清理残留错误不能影响真正的失败）
func TestTransaction_RollbackWhenFnReturnsError(t *testing.T) {
	engine := openTestDB(t)

	_, err := Transaction(context.Background(), func(ctx context.Context) (interface{}, error) {
		if e := NewOrm(ctx).Exec("INSERT INTO " + testTable + " (id, v) VALUES (2, 2)").Error(); e != nil {
			return nil, e
		}
		return nil, errors.New("boom")
	})

	if err == nil || err.Error() != "boom" {
		t.Fatalf("应返回闭包的错误，实际 %v", err)
	}
	if n := countRows(t, engine, 2); n != 0 {
		t.Fatalf("事务应已回滚，实际行数 %d", n)
	}
}

// Expr 的零参、单占位符、多占位符三种形态都能用
func TestExpr_SupportsZeroSingleAndMultipleArgs(t *testing.T) {
	engine := openTestDB(t)

	if err := engine.Exec("INSERT INTO " + testTable + " (id, v) VALUES (8, 1)").Error; err != nil {
		t.Fatalf("准备数据失败: %v", err)
	}

	ctx := context.Background()
	zero := NewOrm(ctx).Table(testTable).Where("id = ?", 8).UpdateColumn("v", Expr("IF(1 = 1, 10, v)")).Error()
	single := NewOrm(ctx).Table(testTable).Where("id = ?", 8).UpdateColumn("v", Expr("v + ?", 1)).Error()
	multi := NewOrm(ctx).Table(testTable).Where("id = ?", 8).UpdateColumn("v", Expr("v + ? * ?", 2, 3)).Error()

	if zero != nil || single != nil || multi != nil {
		t.Fatalf("Expr 三种形态都应可用：zero=%v single=%v multi=%v", zero, single, multi)
	}
	if v := readValue(t, engine, 8); v != 17 {
		t.Fatalf("10 + 1 + 2*3 = 17，实际 %d", v)
	}
}
