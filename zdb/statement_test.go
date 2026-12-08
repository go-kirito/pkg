/**
 * zdb 语句隔离的用例：一条语句执行完，句柄上的条件随之清空，下一条语句从干净的状态开始。
 * Count 是例外：条件留给下一条语句（先计数再分页的写法靠它），只清错误。
 * 前面的用例走真实库（需要 ZDB_TEST_DSN），末尾的只生成 SQL、不连库，没有数据库的环境也能跑。
 */
package zdb

import (
	"context"
	"errors"
	"strings"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// openSeededDB 建用例表并放入三行：v=1 两行（id 1、3）、v=2 一行（id 2）
func openSeededDB(t *testing.T) {
	t.Helper()
	engine := openTestDB(t)
	if err := engine.Exec("INSERT INTO " + testTable + " (id, v) VALUES (1, 1), (2, 2), (3, 1)").Error; err != nil {
		t.Fatalf("准备数据失败: %v", err)
	}
}

// rowIDs 取结果行的主键，便于断言
func rowIDs(rows []testRow) []int64 {
	ids := make([]int64, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids
}

// 同一个句柄先 First 再 Find：第二条语句只带自己的条件，不继承上一条的 WHERE / ORDER BY / LIMIT
func TestDB_SecondStatementDoesNotInheritConditions(t *testing.T) {
	openSeededDB(t)

	db := NewOrm(context.Background())
	var one testRow
	if e := db.Table(testTable).Where("v = ?", 2).First(&one).Error(); e != nil {
		t.Fatalf("第一条语句失败: %v", e)
	}

	var list []testRow
	if e := db.Table(testTable).Where("v = ?", 1).Find(&list).Error(); e != nil {
		t.Fatalf("第二条语句失败: %v", e)
	}
	if ids := rowIDs(list); len(ids) != 2 {
		t.Fatalf("第二条语句只带自己的条件 v=1，应返回 2 行，实际 %v", ids)
	}
}

// 上一条语句的错误（这里是一次未命中）不会带到下一条语句
func TestDB_ErrorOfPreviousStatementNotCarriedOver(t *testing.T) {
	openSeededDB(t)

	db := NewOrm(context.Background())
	var one testRow
	if e := db.Table(testTable).Where("id = ?", 999).First(&one).Error(); !errors.Is(e, ErrRecordNotFound) {
		t.Fatalf("第一条语句应未命中，实际 err=%v", e)
	}

	var list []testRow
	if e := db.Table(testTable).Where("v = ?", 2).Find(&list).Error(); e != nil {
		t.Fatalf("未命中已经在上一条语句里处理过，第二条语句不应再报它：%v", e)
	}
	if ids := rowIDs(list); len(ids) != 1 || ids[0] != 2 {
		t.Fatalf("第二条语句应查到 v=2 的一行，实际 %v", ids)
	}
}

// 事务里不重新 NewOrm、接着用同一个句柄：同样不继承
func TestDB_TxHandleResetsBetweenStatements(t *testing.T) {
	openSeededDB(t)

	var ids []int64
	_, txErr := Transaction(context.Background(), func(ctx context.Context) (interface{}, error) {
		db := NewOrm(ctx)
		var one testRow
		if e := db.Table(testTable).Where("v = ?", 2).First(&one).Error(); e != nil {
			return nil, e
		}
		var list []testRow
		if e := db.Table(testTable).Where("v = ?", 1).Find(&list).Error(); e != nil {
			return nil, e
		}
		ids = rowIDs(list)
		return nil, nil
	})
	if txErr != nil {
		t.Fatalf("事务失败: %v", txErr)
	}
	if len(ids) != 2 {
		t.Fatalf("事务里的第二条语句只带自己的条件，应返回 2 行，实际 %v", ids)
	}
}

// 执行完以后 Error() / RowsAffected() 读到的仍是刚执行那条语句的结果；下一条语句开始后随之更新
func TestDB_ResultsOfLastStatementStayReadable(t *testing.T) {
	openSeededDB(t)

	db := NewOrm(context.Background())
	res := db.Table(testTable).Where("id = ?", 1).UpdateColumn("v", 5)
	if e := res.Error(); e != nil {
		t.Fatalf("更新失败: %v", e)
	}
	if n := res.RowsAffected(); n != 1 {
		t.Fatalf("刚执行的更新应影响 1 行，实际 %d", n)
	}

	var list []testRow
	if e := db.Table(testTable).Where("v = ?", 1).Find(&list).Error(); e != nil {
		t.Fatalf("查询失败: %v", e)
	}
	if n := db.RowsAffected(); n != 1 {
		t.Fatalf("换成查询以后行数应随之更新（id=1 已改成 v=5，v=1 只剩 1 行），实际 %d", n)
	}
}

// Count 是例外：条件留给下一条语句——「先计数再分页」的既有写法不用改
func TestDB_CountKeepsConditionsForNextStatement(t *testing.T) {
	openSeededDB(t)

	orm := NewOrm(context.Background()).Table(testTable).Where("v = ?", 1)

	var total int64
	if e := orm.Count(&total).Error(); e != nil {
		t.Fatalf("Count 失败: %v", e)
	}
	if total != 2 {
		t.Fatalf("Count 应为 2，实际 %d", total)
	}

	var page []testRow
	if e := orm.Offset(1).Limit(1).Find(&page).Error(); e != nil {
		t.Fatalf("分页查询失败: %v", e)
	}
	if ids := rowIDs(page); len(ids) != 1 || ids[0] != 3 {
		t.Fatalf("分页应带着 Count 之前的条件，第 2 条、每页 1 条应是 id=3，实际 %v", ids)
	}
}

// Count 之后的下一条语句执行完，条件照常清空：例外只延续一条语句
func TestDB_CountExceptionEndsAfterNextStatement(t *testing.T) {
	openSeededDB(t)

	orm := NewOrm(context.Background()).Table(testTable).Where("v = ?", 1)
	var total int64
	if e := orm.Count(&total).Error(); e != nil {
		t.Fatalf("Count 失败: %v", e)
	}
	var page []testRow
	if e := orm.Find(&page).Error(); e != nil {
		t.Fatalf("查询失败: %v", e)
	}

	if e := orm.Table(testTable).Count(&total).Error(); e != nil {
		t.Fatalf("再 Count 失败: %v", e)
	}
	if total != 3 {
		t.Fatalf("分页查询执行完后条件应已清空，再 Count 应统计全表 3 行，实际 %d", total)
	}
}

// openDryRun 把 dm / tm 指向一个不连库的 DryRun 引擎：只生成 SQL、不执行，用来断言语句长什么样
func openDryRun(t *testing.T) {
	t.Helper()

	//连接串是占位的：跳过取版本号与自动探活，全程不连库
	engine, err := gorm.Open(mysql.New(mysql.Config{
		DSN:                       "dryrun:dryrun@tcp(127.0.0.1:3306)/dryrun",
		SkipInitializeWithVersion: true,
	}), &gorm.Config{
		DryRun:               true,
		DisableAutomaticPing: true,
		NamingStrategy:       schema.NamingStrategy{SingularTable: true},
	})
	if err != nil {
		t.Fatalf("打开 DryRun 引擎失败: %v", err)
	}

	dm = &dbManager{opts: map[string]*Options{}, dbs: map[string]*gorm.DB{"default": engine}}
	tm = newTxManager()
}

// generatedSQL 取句柄上刚生成（或刚执行）的语句
func generatedSQL(db *DB) string {
	return db.orm.Statement.SQL.String()
}

// 第二条语句生成的 SQL 里没有上一条语句的 WHERE / ORDER BY / LIMIT
func TestDB_GeneratedSQLOfSecondStatementIsClean(t *testing.T) {
	openDryRun(t)

	db := NewOrm(context.Background())
	var one testRow
	db.Table(testTable).Where("id = ?", 3).First(&one)
	var list []testRow
	db.Table(testTable).Where("v = ?", 1).Find(&list)

	sql := generatedSQL(db)
	t.Logf("第二条语句: %s", sql)
	if !strings.Contains(sql, "WHERE v = ?") {
		t.Fatalf("第二条语句应带上自己的条件：%s", sql)
	}
	for _, leftover := range []string{"id = ?", "ORDER BY", "LIMIT"} {
		if strings.Contains(sql, leftover) {
			t.Fatalf("第二条语句继承了上一条语句的 %q：%s", leftover, sql)
		}
	}
}
