#!/bin/sh
# Build the same empty GridView with successive dependencies linked.
set -eu
cd "$(dirname "$0")/../.."
work=$(mktemp -d ./qa/desktop/size.XXXXXXXX)
trap 'rm -rf -- "$work"' EXIT
for mode in native sqlite media; do
 cat > "$work/main.go" <<'GO'
package main
import ("github.com/egoist/mygo";"github.com/egoist/mygo/ui")
GO
 if [ "$mode" != native ]; then echo 'import _ "github.com/mattn/go-sqlite3"' >> "$work/main.go"; fi
 if [ "$mode" = media ]; then
  echo 'import ("autophoto/internal/adapters/media";"os";"context")' >> "$work/main.go"
  echo 'func init(){if len(os.Args)>1{media.Load(context.Background(),os.Args[1],media.Quick,1280,nil)}}' >> "$work/main.go"
 fi
 cat >> "$work/main.go" <<'GO'
func main(){
 mygo.App.WhenReady(func(){
 mygo.NewWindow(mygo.WindowOptions{Title:"Auto Photo",Content:ui.View(func(c *ui.Context){
 ui.GridView(c,nil,1,178,179,func(i int){ui.Text(c,"照片库")}).Grow(1)
 })})
 })
 if err:=mygo.App.Run();err!=nil{panic(err)}
}
GO
 go build -trimpath -buildvcs=false -tags sqlite_fts5 -ldflags='-s -w' -o "$work/$mode" "$work/main.go"
 printf '%s executable %s B, gzip %s B\n' "$mode" "$(stat -c %s "$work/$mode")" "$(gzip -9nc "$work/$mode"|wc -c)"
done
