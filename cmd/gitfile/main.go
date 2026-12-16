package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
)

const defaultConfig = "gitfile.json"

func usage(fs *flag.FlagSet) {
	fmt.Fprintf(os.Stderr, "usage: gitfile [-c CONFIG] [--root ROOT] <command> [options]\n")
	fmt.Fprintf(os.Stderr, "\ncommands:\n")
	fmt.Fprintf(os.Stderr, "  sync    fetch upstream, rebuild baseline + work tree, apply patches\n")
	fmt.Fprintf(os.Stderr, "  update-ref  point the pinned upstream ref at the upstream HEAD\n")
	fmt.Fprintf(os.Stderr, "  update  regenerate per-file patches from the working tree\n")
	fmt.Fprintf(os.Stderr, "  revert  restore files from the baseline and drop their patches\n")
	fmt.Fprintf(os.Stderr, "  apply   apply existing patches without fetching upstream\n")
	fmt.Fprintf(os.Stderr, "  status  list patches and their applied state\n")
	fmt.Fprintf(os.Stderr, "  export  write all per-file patches as one combined patch\n")
}

func main() {
	os.Exit(runCLI(os.Args[1:]))
}

func runCLI(argv []string) int {
	global := flag.NewFlagSet("gitfile", flag.ContinueOnError)
	global.SetOutput(os.Stderr)
	configPath := defaultConfig
	global.StringVar(&configPath, "c", defaultConfig, "config file")
	global.StringVar(&configPath, "config", defaultConfig, "config file")
	rootOverride := ""
	global.StringVar(&rootOverride, "root", "", "project root")
	global.Usage = func() { usage(global) }
	if err := global.Parse(argv); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	rest := global.Args()
	if len(rest) == 0 {
		usage(global)
		return 2
	}
	command := rest[0]
	subArgs := rest[1:]

	subFlags := flag.NewFlagSet(command, flag.ContinueOnError)
	subFlags.SetOutput(os.Stderr)
	var syncOpt syncArgs
	var updateOpt updateArgs
	var applyOpt applyArgs
	var exportOpt exportArgs
	var revertOpt revertArgs
	switch command {
	case "sync":
		subFlags.BoolVar(&syncOpt.noRegen, "no-regen", false, "do not rewrite patches after a clean rebase")
	case "update-ref":
	case "update":
		subFlags.BoolVar(&updateOpt.force, "force", false, "record even if conflict markers/.rej files remain")
	case "revert":
		revertOpt.paths = subArgs
	case "apply":
		subFlags.BoolVar(&applyOpt.check, "check", false, "only check that patches apply")
	case "status":
	case "export":
		subFlags.StringVar(&exportOpt.output, "o", "", "output file")
		subFlags.StringVar(&exportOpt.output, "output", "", "output file")
		subFlags.BoolVar(&exportOpt.stdout, "stdout", false, "write the combined patch to stdout")
		subFlags.BoolVar(&exportOpt.noCheck, "no-check", false, "skip verifying against the upstream checkout")
	default:
		fmt.Fprintf(os.Stderr, "gitfile: error: unknown command: %s\n", command)
		return 2
	}
	if command != "revert" {
		if err := subFlags.Parse(subArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if subFlags.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "gitfile: error: unexpected argument: %s\n", subFlags.Arg(0))
			return 2
		}
	}
	if command == "revert" && len(revertOpt.paths) == 0 {
		fmt.Fprintf(os.Stderr, "gitfile: error: revert requires at least one PATH\n")
		return 2
	}

	cfg, root, err := loadConfig(configPath, rootOverride)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gitfile: error: %s\n", err)
		return 1
	}
	var code int
	switch command {
	case "sync":
		code, err = cmdSync(cfg, root, syncOpt)
	case "update-ref":
		code, err = cmdUpdateRef(cfg, root)
	case "update":
		code, err = cmdUpdate(cfg, root, updateOpt)
	case "revert":
		code, err = cmdRevert(cfg, root, revertOpt)
	case "apply":
		code, err = cmdApply(cfg, root, applyOpt)
	case "status":
		code, err = cmdStatus(cfg, root)
	case "export":
		code, err = cmdExport(cfg, root, exportOpt)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "gitfile: error: %s\n", err)
		return 1
	}
	return code
}
