package flag

import "flag"

type explicit map[string]bool

func (e explicit) IsSet(name string) bool {
	return e[name]
}

func visited(fs *flag.FlagSet) explicit {
	e := explicit{}
	fs.Visit(func(f *flag.Flag) {
		e[f.Name] = true
	})
	return e
}

func configPathVar(fs *flag.FlagSet, p *string) {
	fs.StringVar(p, "c", "", "путь до файла конфигурации в формате JSON")
	fs.StringVar(p, "config", "", "путь до файла конфигурации в формате JSON (синоним -c)")
}
