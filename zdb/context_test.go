/**
 * zdb 上下文透传的真实库用例：ctx 超时或取消时，SQL 应当失败、事务应当回滚。
 * 连接串同样取自 ZDB_TEST_DSN；用例骨架在 zdb_test.go。
 */
package zdb

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// 已经取消的 ctx 不能再执行语句
func TestNewOrm_CanceledContextFailsStatement(t *testing.T) {
	engine := openTestDB(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := NewOrm(ctx).Exec("INSERT INTO " + testTable + " (id, v) VALUES (3, 3)").Error()

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ctx 已取消，语句应失败并返回 context.Canceled，实际 err=%v", err)
	}
	if n := countRows(t, engine, 3); n != 0 {
		t.Fatalf("取消后不应落库，实际行数 %d", n)
	}
}

// 带超时的 ctx：到点后慢 SQL 应被打断
func TestNewOrm_DeadlineStopsSlowQuery(t *testing.T) {
	openTestDB(t)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	err := NewOrm(ctx).Exec("SELECT SLEEP(1)").Error()

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("超时后慢 SQL 应失败并返回 context.DeadlineExceeded，实际 err=%v", err)
	}
	if elapsed := time.Since(start); elapsed > 900*time.Millisecond {
		t.Fatalf("超时没有打断慢 SQL，耗时 %s", elapsed)
	}
}

// 事务执行中 ctx 被取消：后续语句失败、事务回滚
func TestTransaction_CancelDuringTxFailsAndRollsBack(t *testing.T) {
	engine := openTestDB(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	entered, release := make(chan struct{}), make(chan struct{})
	var (
		wg    sync.WaitGroup
		txErr error
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, txErr = Transaction(ctx, func(ctx context.Context) (interface{}, error) {
			if e := NewOrm(ctx).Exec("INSERT INTO " + testTable + " (id, v) VALUES (4, 4)").Error(); e != nil {
				return nil, e
			}
			close(entered)
			<-release
			var row testRow
			if e := NewOrm(ctx).Where("id = ?", 4).First(&row).Error(); e != nil {
				return nil, e // 取消后语句失败：向上传，事务回滚
			}
			return nil, nil
		})
	}()

	<-entered
	cancel()
	close(release)
	wg.Wait()

	if txErr == nil {
		t.Fatalf("取消后事务不应提交成功")
	}
	if n := countRows(t, engine, 4); n != 0 {
		t.Fatalf("事务应已回滚，实际行数 %d", n)
	}
}

// 事务执行中 ctx 被取消：即使闭包不检查语句错误，也提交不了
func TestTransaction_CancelDuringTxUncheckedStatementCannotCommit(t *testing.T) {
	engine := openTestDB(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	entered, release := make(chan struct{}), make(chan struct{})
	var (
		wg    sync.WaitGroup
		txErr error
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, txErr = Transaction(ctx, func(ctx context.Context) (interface{}, error) {
			if e := NewOrm(ctx).Exec("INSERT INTO " + testTable + " (id, v) VALUES (5, 5)").Error(); e != nil {
				return nil, e
			}
			close(entered)
			<-release
			// 第二条语句的错误故意不检查：取消之后它也不该被提交
			_ = NewOrm(ctx).Exec("INSERT INTO " + testTable + " (id, v) VALUES (6, 6)")
			return nil, nil
		})
	}()

	<-entered
	cancel()
	close(release)
	wg.Wait()

	if txErr == nil {
		t.Fatalf("取消后事务不应提交成功")
	}
	if n5, n6 := countRows(t, engine, 5), countRows(t, engine, 6); n5 != 0 || n6 != 0 {
		t.Fatalf("事务应已回滚，实际行数 id5=%d id6=%d", n5, n6)
	}
}

// 用已经取消的 ctx 开事务：返回错误，而不是 panic
func TestTransaction_CanceledContextReturnsErrorNotPanic(t *testing.T) {
	engine := openTestDB(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var txErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("ctx 已取消时开事务不应 panic：%v", r)
			}
		}()
		_, txErr = Transaction(ctx, func(ctx context.Context) (interface{}, error) {
			return nil, NewOrm(ctx).Exec("INSERT INTO " + testTable + " (id, v) VALUES (7, 7)").Error()
		})
	}()

	if txErr == nil {
		t.Fatalf("ctx 已取消，事务不应成功")
	}
	if n := countRows(t, engine, 7); n != 0 {
		t.Fatalf("取消后不应落库，实际行数 %d", n)
	}
}
