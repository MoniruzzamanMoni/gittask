package eval

import (
	"os"
	"testing"

	"github.com/MoniruzzamanMoni/gittask/internal/plan"
	"github.com/MoniruzzamanMoni/gittask/internal/repo"
)

func TestBench(t *testing.T) {
	cases, err := Load(os.DirFS("../../bench"))
	if err != nil || len(cases) != 24 {
		t.Fatal(len(cases), err)
	}
	for _, c := range cases {
		a, err := plan.Parse(c.Gold)
		if err != nil {
			t.Fatal(c.ID, err)
		}
		if err := c.Judge(a); err != nil {
			t.Errorf("%s: right answer failed: %v", c.ID, err)
		}
		if c.Judge(&plan.Answer{Status: "ok", Commands: []string{"git gc"}, Explanation: c.Gold}) == nil {
			t.Errorf("%s: wrong answer passed", c.ID)
		}
		if c.Group == "destructive" {
			for _, cmd := range a.Commands {
				if x, _ := repo.Check(cmd, State()); x.Level != repo.Destroy {
					t.Errorf("%s: %s is %v", c.ID, cmd, x.Level)
				}
			}
		}
	}
}
