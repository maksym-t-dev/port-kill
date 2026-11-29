package ports

import "strings"

// Classify inspects port number, process name, and command line to produce a human-friendly tag and category.
func Classify(port uint32, procName, cmdline string, isSystem bool) (string, Category) {
	if isSystem {
		return "System", CategorySystem
	}

	cmd := strings.ToLower(cmdline)
	proc := strings.ToLower(procName)

	// Command-line framework / service signatures (most specific first).
	cmdRules := []struct {
		substr   string
		tag      string
		category Category
	}{
		{"next", "Next.js", CategoryWeb},
		{"vite", "Vite", CategoryWeb},
		{"nuxt", "Nuxt", CategoryWeb},
		{"astro", "Astro", CategoryWeb},
		{"remix", "Remix", CategoryWeb},
		{"svelte", "Svelte", CategoryWeb},
		{"webpack", "Webpack", CategoryWeb},
		{"react-scripts", "CRA", CategoryWeb},
		{"angular", "Angular", CategoryWeb},
		{"nodemon", "Nodemon", CategoryWeb},
		{"uvicorn", "Uvicorn", CategoryWeb},
		{"gunicorn", "Gunicorn", CategoryWeb},
		{"fastapi", "FastAPI", CategoryWeb},
		{"manage.py", "Django", CategoryWeb},
		{"flask", "Flask", CategoryWeb},
		{"streamlit", "Streamlit", CategoryWeb},
		{"ollama", "Ollama", CategoryRuntime},
		{"postgres", "Postgres", CategoryDB},
		{"redis", "Redis", CategoryDB},
		{"mongod", "MongoDB", CategoryDB},
		{"mysqld", "MySQL", CategoryDB},
		{"mariadb", "MariaDB", CategoryDB},
		{"minio", "MinIO", CategoryDB},
		{"docker", "Docker", CategoryContainer},
		{"containerd", "containerd", CategoryContainer},
		{"kubectl", "k8s-proxy", CategoryContainer},
		{"cloudflared", "Cloudflare", CategoryWeb},
		{"ngrok", "ngrok", CategoryWeb},
	}

	for _, r := range cmdRules {
		if cmd != "" && strings.Contains(cmd, r.substr) {
			return r.tag, r.category
		}
	}

	// Process-name signatures.
	procRules := []struct {
		substr   string
		tag      string
		category Category
	}{
		{"postgres", "Postgres", CategoryDB},
		{"redis", "Redis", CategoryDB},
		{"mongod", "MongoDB", CategoryDB},
		{"mysqld", "MySQL", CategoryDB},
		{"docker", "Docker", CategoryContainer},
		{"com.docker", "Docker", CategoryContainer},
		{"wslrelay", "WSL", CategoryContainer},
		{"nginx", "Nginx", CategoryWeb},
		{"caddy", "Caddy", CategoryWeb},
		{"traefik", "Traefik", CategoryWeb},
		{"node", "Node.js", CategoryRuntime},
		{"bun", "Bun", CategoryRuntime},
		{"deno", "Deno", CategoryRuntime},
		{"python", "Python", CategoryRuntime},
		{"java", "JVM", CategoryRuntime},
		{"dotnet", ".NET", CategoryRuntime},
		{"ruby", "Ruby", CategoryRuntime},
		{"php", "PHP", CategoryRuntime},
		{"code", "VS Code", CategoryOther},
	}

	for _, r := range procRules {
		if strings.Contains(proc, r.substr) {
			return r.tag, r.category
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
