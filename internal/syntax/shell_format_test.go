package syntax_test

import (
	"testing"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func TestShellFormat(t *testing.T) {
	grammar := lexical.Grammar("main.bash")
	for _, tc := range []struct{ dirty, clean string }{
		{`run(){
local   foo=1   bar="two   words"
for   f   in "$@";   do
 if    [[  "$f"    ==   "$bar"  ]]    &&    ok;   then
printf   '%s   %s'    "$f"   "$bar"
 elif   [[ -z   "$f" ]]; then
skip
 else
break
      fi
done
 }`, `run() {
  local foo=1 bar="two   words"
  for f in "$@"; do
    if [[ "$f" == "$bar" ]] && ok; then
      printf '%s   %s' "$f" "$bar"
    elif [[ -z "$f" ]]; then
      skip
    else
      break
    fi
  done
}`},
		{`print() {
cat <<'END'
    skip   this
END
echo    "a    b"    $(echo    foo)   x"$y"  2>&1
echo   "${name:-a    b}" >   "$file"
echo    1    <(echo    foo)
x=$((a+2))
}`, `print() {
  cat <<'END'
    skip   this
END
  echo "a    b" $(echo    foo) x"$y"  2>&1
  echo "${name:-a    b}" >   "$file"
  echo 1 <(echo    foo)
  x=$((a+2))
}`},
		{`if    eval   "((  \${#${array}[@]}   > 0  ))"; then
echo    "((  shell text ))"
fi`, `if eval "((  \${#${array}[@]}   > 0  ))"; then
  echo "((  shell text ))"
fi`},
		{"echo   a\nif true; then\n", "echo   a\nif true; then\n"},
	} {
		format := func(src string) []protocol.TextEdit {
			return syntax.Format([]byte(src), grammar, "shellscript", syntax.FormatOptions{TabSize: 2, InsertSpaces: true})
		}
		got := tc.dirty
		edits := format(got)
		limit := len(got)
		for i := len(edits) - 1; i >= 0; i-- {
			e := edits[i]
			from, startOK := protocol.Offset(tc.dirty, e.Range.Start)
			to, endOK := protocol.Offset(tc.dirty, e.Range.End)
			if !startOK || !endOK || from > to || to > limit {
				t.Fatalf("invalid edit %v", e)
			}
			got = got[:from] + e.NewText + got[to:]
			limit = from
		}
		if got != tc.clean || len(format(got)) != 0 {
			t.Errorf("got %q, want idempotent %q", got, tc.clean)
		}
	}
}
