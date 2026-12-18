package desktop

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/dimetron/pi-bot/internal/watch"
)

// TestReplaySnapshots writes the HTML the UI receives for a streamed reply,
// raw and stabilized, when PIBOT_REPLAY_OUT is set. Used for the flicker RCA.
func TestReplaySnapshots(t *testing.T) {
	out := os.Getenv("PIBOT_REPLAY_OUT")
	if out == "" {
		t.Skip("set PIBOT_REPLAY_OUT")
	}
	reply := "# Коротка відповідь\n\n- Заголовок задає тему відповіді.\n- Список із пʼяти пунктів тримає структуру.\n- Кожен пункт короткий, без зайвих деталей.\n- Блок коду показує приклад на Go.\n- Формат Markdown зберігає читабельність.\n\n```go\npackage main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"Hello, world!\")\n}\n```\n\nГотово: заголовок, пʼять пунктів і приклад коду на Go."
	svc := New(nil, "", watch.New(nil, nil), func(string, any) {})
	var raw, stable []string
	p := newPartStream()
	// Token-sized chunks like the live trace: ~8-30 bytes, split on runes.
	runes := []rune(reply)
	for i := 0; i < len(runes); {
		n := 3 + i%9
		if i+n > len(runes) {
			n = len(runes) - i
		}
		chunk := string(runes[i : i+n])
		i += n
		raw = append(raw, svc.Markdown(string(runes[:i])))
		if md, ok := p.add("a", chunk, true); ok {
			stable = append(stable, svc.Markdown(md))
		}
	}
	for _, md := range p.finish() {
		stable = append(stable, svc.Markdown(md))
	}
	b, _ := json.Marshal(map[string][]string{"raw": raw, "stable": stable})
	if err := os.WriteFile(out, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stable[len(stable)-1], "Готово") {
		t.Fatal("final render incomplete")
	}
}
