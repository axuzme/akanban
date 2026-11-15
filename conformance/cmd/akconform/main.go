// Command akconform executa a suíte de conformidade do akanban contra
// um servidor: `akconform -config conf.json [-level 3] [-json out.json]
// [-md out.md] [-only cap[,cap]] [-strict] [-stress] [-list]`.
// Exit code 0 só se nenhum check falhar (e, com -strict, nenhum SKIP exigido).
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"github.com/axuzme/akanban/conformance/checks"
	"github.com/axuzme/akanban/conformance/runner"
)

// main lê flags, executa a suíte e escreve os relatórios.
func main() { os.Exit(run()) }

// run é main testável: devolve o exit code.
func run() int {
	cfgPath := flag.String("config", "conf.json", "caminho da conf.json")
	level := flag.Int("level", 0, "nível a exigir (1..3); 0 = nível declarado pelo servidor")
	jsonOut := flag.String("json", "", "grava o relatório JSON neste arquivo")
	mdOut := flag.String("md", "", "grava o relatório Markdown neste arquivo")
	only := flag.String("only", "", "grupos/IDs separados por vírgula (ex.: cards,AK-SYNC)")
	strict := flag.Bool("strict", false, "SKIP de capability do nível pedido também reprova")
	stress := flag.Bool("stress", false, "inclui checks de estresse (rate limit 429)")
	timeout := flag.Int("timeout", 90, "timeout por check, em segundos")
	list := flag.Bool("list", false, "lista os checks e sai")
	flag.Parse()

	all := checks.All()
	if *list {
		for _, c := range all {
			fmt.Printf("%s\t%s\tL%d\t%s\t%s\n", c.ID, c.Cap, c.Level, c.Spec, c.Desc)
		}
		fmt.Printf("%d checks\n", len(all))
		return 0
	}
	cfg, err := runner.LoadConfig(*cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		return 2
	}
	var onlyList []string
	if *only != "" {
		onlyList = strings.Split(*only, ",")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	rep := runner.Run(ctx, cfg, all, runner.Options{Level: *level, Only: onlyList, Strict: *strict, Stress: *stress, Timeout: *timeout})
	if *jsonOut != "" {
		if err := rep.WriteJSON(*jsonOut); err != nil {
			fmt.Fprintln(os.Stderr, "erro gravando JSON:", err)
			return 2
		}
	}
	if *mdOut != "" {
		if err := rep.WriteMarkdown(*mdOut); err != nil {
			fmt.Fprintln(os.Stderr, "erro gravando Markdown:", err)
			return 2
		}
	}
	printSummary(rep)
	return rep.ExitCode()
}

// printSummary imprime o resumo e os FAIL no stdout.
func printSummary(r *runner.Report) {
	fmt.Printf("akanban conformance — %s (%s)\nnível declarado L%d, pedido L%d\n", r.Target, r.Implementation, r.DeclaredLevel, r.RequestedLevel)
	if r.SetupError != "" {
		fmt.Println("ERRO DE SETUP:", r.SetupError)
	}
	for _, x := range r.Results {
		if x.Status == runner.Fail {
			fmt.Printf("FAIL %s %s\n", x.ID, x.Desc)
			for _, m := range x.Messages {
				fmt.Printf("     - %s\n", m)
			}
		}
	}
	fmt.Printf("PASS %d  FAIL %d  SKIP %d  (%d ms)\n", r.Summary.Pass, r.Summary.Fail, r.Summary.Skip, r.DurationMS)
}
