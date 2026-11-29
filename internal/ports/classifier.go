package ports

import "strings"

// Classify inspects port number, process name, and command line to produce a human-friendly tag and category.
func Classify(port uint32, procName, cmdline string, isSystem bool) (string, Category) {
	if isSystem {
		return "System", CategorySystem
	}

	tokens := cmdlineTokens(cmdline)

	// Command-line framework / service signatures (most specific first).
	cmdRules := []struct {
		tokens   []string
		prefixes []string
		tag      string
		category Category
	}{
		{tokens: []string{"next", "next-server"}, tag: "Next.js", category: CategoryWeb},
		{tokens: []string{"vite"}, tag: "Vite", category: CategoryWeb},
		{tokens: []string{"nuxt", "nuxi"}, tag: "Nuxt", category: CategoryWeb},
		{tokens: []string{"astro"}, tag: "Astro", category: CategoryWeb},
		{tokens: []string{"remix", "remix-serve", "remix-run"}, tag: "Remix", category: CategoryWeb},
		{tokens: []string{"svelte", "svelte-kit", "sveltekit", "sveltejs"}, tag: "Svelte", category: CategoryWeb},
		{tokens: []string{"webpack", "webpack-dev-server", "webpack-cli"}, tag: "Webpack", category: CategoryWeb},
		{tokens: []string{"react-scripts"}, tag: "CRA", category: CategoryWeb},
		{tokens: []string{"angular"}, tag: "Angular", category: CategoryWeb},
		{tokens: []string{"nodemon"}, tag: "Nodemon", category: CategoryWeb},
		{tokens: []string{"uvicorn"}, tag: "Uvicorn", category: CategoryWeb},
		{tokens: []string{"gunicorn"}, tag: "Gunicorn", category: CategoryWeb},
		{tokens: []string{"fastapi"}, tag: "FastAPI", category: CategoryWeb},
		{tokens: []string{"manage.py"}, tag: "Django", category: CategoryWeb},
		{tokens: []string{"flask"}, tag: "Flask", category: CategoryWeb},
		{tokens: []string{"streamlit"}, tag: "Streamlit", category: CategoryWeb},
		{tokens: []string{"ollama"}, tag: "Ollama", category: CategoryRuntime},
		{tokens: []string{"postgres", "postgresql", "postmaster"}, tag: "Postgres", category: CategoryDB},
		{tokens: []string{"redis", "redis-server", "redis-sentinel"}, tag: "Redis", category: CategoryDB},
		{tokens: []string{"mongod", "mongos"}, tag: "MongoDB", category: CategoryDB},
		{tokens: []string{"mysqld"}, tag: "MySQL", category: CategoryDB},
		{tokens: []string{"mariadb", "mariadbd"}, tag: "MariaDB", category: CategoryDB},
		{tokens: []string{"minio"}, tag: "MinIO", category: CategoryDB},
		{tokens: []string{"docker", "dockerd", "docker-proxy"}, prefixes: []string{"com.docker."}, tag: "Docker", category: CategoryContainer},
		{tokens: []string{"containerd"}, prefixes: []string{"containerd-shim"}, tag: "containerd", category: CategoryContainer},
		{tokens: []string{"kubectl"}, tag: "k8s-proxy", category: CategoryContainer},
		{tokens: []string{"cloudflared"}, tag: "Cloudflare", category: CategoryWeb},
		{tokens: []string{"ngrok"}, tag: "ngrok", category: CategoryWeb},
	}

	if len(tokens) > 0 {
		for _, r := range cmdRules {
			if matchTokens(tokens, r.tokens, r.prefixes) {
				return r.tag, r.category
			}
		}
	}

	// Process-name signatures matched against the normalized binary basename.
	baseProc := normalizeProcName(procName)
	procRules := []struct {
		match    func(string) bool
		tag      string
		category Category
	}{
		{
			match:    func(p string) bool { return p == "postgres" || p == "postmaster" || strings.HasPrefix(p, "postgres-") },
			tag:      "Postgres",
			category: CategoryDB,
		},
		{
			match:    func(p string) bool { return p == "redis" || p == "redis-server" || p == "redis-sentinel" },
			tag:      "Redis",
			category: CategoryDB,
		},
		{
			match:    func(p string) bool { return p == "mongod" || p == "mongos" },
			tag:      "MongoDB",
			category: CategoryDB,
		},
		{
			match:    func(p string) bool { return p == "mysqld" },
			tag:      "MySQL",
			category: CategoryDB,
		},
		{
			match:    func(p string) bool { return p == "mariadbd" || p == "mariadb" },
			tag:      "MariaDB",
			category: CategoryDB,
		},
		{
			match: func(p string) bool {
				return p == "docker" || p == "dockerd" || strings.HasPrefix(p, "docker-") || strings.HasPrefix(p, "com.docker")
			},
			tag:      "Docker",
			category: CategoryContainer,
		},
		{
			match:    func(p string) bool { return p == "wslrelay" },
			tag:      "WSL",
			category: CategoryContainer,
		},
		{
			match:    func(p string) bool { return p == "nginx" },
			tag:      "Nginx",
			category: CategoryWeb,
		},
		{
			match:    func(p string) bool { return p == "caddy" },
			tag:      "Caddy",
			category: CategoryWeb,
		},
		{
			match:    func(p string) bool { return p == "traefik" },
			tag:      "Traefik",
			category: CategoryWeb,
		},
		{
			match:    func(p string) bool { return matchVersioned(p, "node") || p == "nodejs" },
			tag:      "Node.js",
			category: CategoryRuntime,
		},
		{
			match:    func(p string) bool { return p == "bun" || p == "bunx" },
			tag:      "Bun",
			category: CategoryRuntime,
		},
		{
			match:    func(p string) bool { return p == "deno" },
			tag:      "Deno",
			category: CategoryRuntime,
		},
		{
			match:    func(p string) bool { return matchVersioned(p, "python") || matchVersioned(p, "pythonw") },
			tag:      "Python",
			category: CategoryRuntime,
		},
		{
			match:    func(p string) bool { return p == "java" || p == "javaw" },
			tag:      "JVM",
			category: CategoryRuntime,
		},
		{
			match:    func(p string) bool { return p == "dotnet" },
			tag:      ".NET",
			category: CategoryRuntime,
		},
		{
			match:    func(p string) bool { return matchVersioned(p, "ruby") },
			tag:      "Ruby",
			category: CategoryRuntime,
		},
		{
			match:    func(p string) bool { return matchVersioned(p, "php") || matchVersioned(p, "php-fpm") || p == "php-cgi" },
			tag:      "PHP",
			category: CategoryRuntime,
		},
		{
			match: func(p string) bool {
				return p == "code" || p == "code-insiders" || p == "code-tunnel" || p == "code-server" || strings.HasPrefix(p, "code helper")
			},
			tag:      "VS Code",
			category: CategoryOther,
		},
	}

	if baseProc != "" {
		for _, r := range procRules {
			if r.match(baseProc) {
				return r.tag, r.category
			}
		}
	}

	// Well-known local dev ports as a helpful fallback.
	portTags := map[uint32]struct {
		tag      string
		category Category
	}{
		80:    {"HTTP", CategoryWeb},
		443:   {"HTTPS", CategoryWeb},
		3000:  {"Dev Web", CategoryWeb},
		3001:  {"Dev Web", CategoryWeb},
		4200:  {"Angular", CategoryWeb},
		4321:  {"Astro", CategoryWeb},
		5000:  {"Dev API", CategoryWeb},
		5173:  {"Vite", CategoryWeb},
		5174:  {"Vite", CategoryWeb},
		5432:  {"Postgres", CategoryDB},
		3306:  {"MySQL", CategoryDB},
		6379:  {"Redis", CategoryDB},
		8000:  {"Dev API", CategoryWeb},
		8080:  {"HTTP Alt", CategoryWeb},
		8443:  {"HTTPS Alt", CategoryWeb},
		9000:  {"Dev Svc", CategoryWeb},
		11434: {"Ollama", CategoryRuntime},
		27017: {"MongoDB", CategoryDB},
	}

	if pt, ok := portTags[port]; ok {
		return pt.tag, pt.category
	}

	return "", CategoryOther
}

var scriptExtensions = []string{
	".exe", ".cmd", ".bat", ".ps1", ".sh",
	".js", ".mjs", ".cjs", ".ts", ".mts", ".cts", ".py",
}

func cmdlineTokens(cmdline string) map[string]struct{} {
	args := splitCmdlineArgs(cmdline)
	if len(args) == 0 {
		return nil
	}

	tokens := make(map[string]struct{}, len(args)*2)
	for _, arg := range args {
		arg = strings.ToLower(strings.TrimSpace(arg))
		if arg == "" || strings.HasPrefix(arg, "-") {
			continue
		}
		segments := strings.FieldsFunc(arg, func(r rune) bool {
			return r == '/' || r == '\\'
		})
		for _, seg := range segments {
			seg = strings.TrimPrefix(seg, "@")
			if seg == "" {
				continue
			}
			tokens[seg] = struct{}{}
			if stem := stripKnownExt(seg); stem != "" && stem != seg {
				tokens[stem] = struct{}{}
			}
		}
	}
	return tokens
}

func splitCmdlineArgs(cmdline string) []string {
	var args []string
	var cur strings.Builder
	var quote rune

	for _, r := range cmdline {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if cur.Len() > 0 {
				args = append(args, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		args = append(args, cur.String())
	}
	return args
}

func stripKnownExt(seg string) string {
	for _, ext := range scriptExtensions {
		if strings.HasSuffix(seg, ext) {
			return strings.TrimSuffix(seg, ext)
		}
	}
	return seg
}

func matchTokens(tokens map[string]struct{}, exact []string, prefixes []string) bool {
	for _, want := range exact {
		if _, ok := tokens[want]; ok {
			return true
		}
	}
	if len(prefixes) > 0 {
		for tok := range tokens {
			for _, pfx := range prefixes {
				if strings.HasPrefix(tok, pfx) {
					return true
				}
			}
		}
	}
	return false
}

func normalizeProcName(procName string) string {
	name := strings.ToLower(strings.TrimSpace(procName))
	if idx := strings.LastIndexAny(name, `/\`); idx >= 0 {
		name = name[idx+1:]
	}
	return strings.TrimSuffix(name, ".exe")
}

// matchVersioned reports whether name equals prefix or is prefix followed by a
// version suffix (digits and dots, optionally preceded by a hyphen, e.g. "python3.12", "php-8.3").
func matchVersioned(name, prefix string) bool {
	if name == prefix {
		return true
	}
	if !strings.HasPrefix(name, prefix) {
		return false
	}
	rest := name[len(prefix):]
	rest = strings.TrimPrefix(rest, "-")
	if rest == "" {
		return false
	}
	hasDigit := false
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if c >= '0' && c <= '9' {
			hasDigit = true
			continue
		}
		if c == '.' {
			continue
		}
		return false
	}
	return hasDigit
}
