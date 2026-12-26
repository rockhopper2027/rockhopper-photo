# SQLite 驱动 M0 对比

2026-12-25，Debian Linux x86-64，Ryzen 7 5700G，16 逻辑 CPU，Go 1.26.0（临时模块自动选择），GCC 16.2.0。本地磁盘，单线程数据库连接，普通未裁剪可执行文件；数据是合成英文文件名，不含照片。下表为依次运行各一次的测量，不是统计基准，其他应用和磁盘缓存会影响结果。

| 驱动 | SQLite | FTS5 | 可执行文件 | 插入 10 万行及 FTS 索引 | 1000 次索引计数 | 1000 次 FTS 精确词查询 |
|---|---|---|---:|---:|---:|---:|
| modernc.org/sqlite v1.64.0，纯 Go | 3.54.1 | 成功 | 10,075,489 B | 562 ms | 797 ms | 63 ms |
| mattn/go-sqlite3 v1.14.55，CGO + sqlite_fts5 | 3.55.0 | 成功 | 8,084,048 B | 404 ms | 369 ms | 39 ms |

这是包含运行时和测试程序的完整二进制大小，不是安装包增量；两者 SQLite 版本不同，不可归因于单一因素。FTS 查询为英文单词与数字；中文分词质量、并发、冷启动、真实图库与平台交叉编译均未评估。CGO 测试启用 `sqlite_fts5`，不带该标签不得假设可用。纯 Go 版本依赖 Go >= 1.26，实际兼容性和发行平台仍需选型验证。

复现：在临时目录运行 `go mod init sqlitebench`，`go get modernc.org/sqlite@v1.64.0 github.com/mattn/go-sqlite3@v1.14.55`，将下列代码保存为 main.go、modern.go、cgo.go，将其中 `/tmp/autophoto-sqlite-bench/` 替换为存在的临时目录，再依次运行 `go build -tags modern -o modern . && ./modern` 和 `go build -tags 'cgo_driver sqlite_fts5' -o cgo . && ./cgo`；`stat -c %s modern cgo` 读取文件大小。程序每次会删除其临时数据库，勿将目录设置为包含重要数据的位置。

`main.go`：

```go
package main
import("database/sql";"fmt";"os";"time")
func main(){os.Remove("/tmp/autophoto-sqlite-bench/"+driver+".db"); db,e:=sql.Open(driver,"/tmp/autophoto-sqlite-bench/"+driver+".db");must(e);defer db.Close();db.SetMaxOpenConns(1);_,e=db.Exec(`CREATE TABLE photos(id INTEGER PRIMARY KEY, name TEXT, rating INTEGER); CREATE INDEX ix_rating ON photos(rating); CREATE VIRTUAL TABLE photos_fts USING fts5(name);`);must(e);start:=time.Now();tx,e:=db.Begin();must(e);a,e:=tx.Prepare("INSERT INTO photos VALUES(?,?,?)");must(e);b,e:=tx.Prepare("INSERT INTO photos_fts(rowid,name) VALUES(?,?)");must(e);for i:=1;i<=100000;i++{name:=fmt.Sprintf("photo landscape %d",i);_,e=a.Exec(i,name,i%5);must(e);_,e=b.Exec(i,name);must(e)};a.Close();b.Close();must(tx.Commit());fmt.Printf("insert_100k=%s\n",time.Since(start));start=time.Now();for i:=0;i<1000;i++{var n int;must(db.QueryRow("SELECT count(*) FROM photos WHERE rating=?",i%5).Scan(&n));if n!=20000{panic(n)}};fmt.Printf("1000_count_queries=%s\n",time.Since(start));start=time.Now();for i:=0;i<1000;i++{var n int;must(db.QueryRow("SELECT count(*) FROM photos_fts WHERE photos_fts MATCH ?",fmt.Sprintf("%d",i+1)).Scan(&n));if n!=1{panic(n)}};fmt.Printf("1000_fts_queries=%s\n",time.Since(start));var v string;must(db.QueryRow("select sqlite_version()").Scan(&v));fmt.Println("sqlite="+v)}
func must(e error){if e!=nil{panic(e)}}

```

`modern.go`：

```go
//go:build modern
package main
import _ "modernc.org/sqlite"
const driver="sqlite"

```

`cgo.go`：

```go
//go:build cgo_driver
package main
import _ "github.com/mattn/go-sqlite3"
const driver="sqlite3"

```
