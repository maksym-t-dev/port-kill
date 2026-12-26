// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package ports

import (
	"strings"
	"testing"
)

func TestClassifyKubectlPortForward(t *testing.T) {
	tests := []struct {
		name     string
		port     uint32
		proc     string
		cmd      string
		isSystem bool
		wantTag  string
		wantCat  Category
	}{
		{
			name:    "basic svc port-forward",
			port:    8080,
			proc:    "kubectl",
			cmd:     "kubectl port-forward svc/api 8080:80",
			wantTag: "k8s: svc/api",
			wantCat: CategoryContainer,
		},
		{
			name:    "service with -n namespace before subcommand",
			port:    5432,
			proc:    "kubectl",
			cmd:     "kubectl -n prod port-forward service/postgres 5432:5432",
			wantTag: "k8s: svc/postgres (prod)",
			wantCat: CategoryContainer,
		},
		{
			name:    "deployment with trailing namespace= and token=",
			port:    3000,
			proc:    "kubectl",
			cmd:     "kubectl port-forward deployment/web-app 3000:80 --namespace=staging --token=supersecret",
			wantTag: "k8s: deploy/web-app (staging)",
			wantCat: CategoryContainer,
		},
		{
			name:    "kubeconfig context and -n with pods/ prefix",
			port:    6379,
			proc:    "kubectl",
			cmd:     "kubectl --kubeconfig /home/u/.kube/cfg --context dev-ctx -n team-a port-forward pods/redis-0 :6379",
			wantTag: "k8s: pod/redis-0 (team-a)",
			wantCat: CategoryContainer,
		},
		{
			name:    "statefulset with --address value flag",
			port:    5432,
			proc:    "kubectl",
			cmd:     "kubectl port-forward --address 0.0.0.0 statefulset/db 5432:5432",
			wantTag: "k8s: sts/db",
			wantCat: CategoryContainer,
		},
		{
			name:    "port-forward without target falls back to k8s-proxy",
			port:    8080,
			proc:    "kubectl",
			cmd:     "kubectl port-forward :8080",
			wantTag: "k8s-proxy",
			wantCat: CategoryContainer,
		},
		{
			name:    "kubectl proxy without port-forward keeps k8s-proxy",
			port:    8001,
			proc:    "kubectl",
			cmd:     "kubectl proxy --port=8001",
			wantTag: "k8s-proxy",
			wantCat: CategoryContainer,
		},
		{
			name:    "kubectl.exe with -n= namespace syntax",
			port:    8080,
			proc:    "kubectl.exe",
			cmd:     `kubectl.exe -n=payments port-forward services/billing 8080:80`,
			wantTag: "k8s: svc/billing (payments)",
			wantCat: CategoryContainer,
		},
		{
			name:    "unix absolute path binary with --namespace space syntax",
			port:    8080,
			proc:    "",
			cmd:     "/usr/local/bin/kubectl --namespace observability port-forward deployments/grafana 8080:3000",
			wantTag: "k8s: deploy/grafana (observability)",
			wantCat: CategoryContainer,
		},
		{
			name:    "quoted windows path binary",
			port:    8080,
			proc:    "kubectl.exe",
			cmd:     `"C:\Program Files\Kubernetes\kubectl.exe" port-forward replicaset/worker 8080`,
			wantTag: "k8s: rs/worker",
			wantCat: CategoryContainer,
		},
		{
			name:    "bare pod name target without slash",
			port:    9090,
			proc:    "kubectl",
			cmd:     "kubectl port-forward prometheus-0 9090:9090 -n monitoring",
			wantTag: "k8s: prometheus-0 (monitoring)",
			wantCat: CategoryContainer,
		},
		{
			name:    "port-forward with single port spec only and no target",
			port:    8080,
			proc:    "kubectl",
			cmd:     "kubectl port-forward 8080",
			wantTag: "k8s-proxy",
			wantCat: CategoryContainer,
		},
		{
			name:    "port-forward with bind IP port spec only and no target",
			port:    8080,
			proc:    "kubectl",
			cmd:     "kubectl port-forward 127.0.0.1:8080:80",
			wantTag: "k8s-proxy",
			wantCat: CategoryContainer,
		},
		{
			name:    "port-forward with ipv6 bind port spec only and no target",
			port:    8080,
			proc:    "kubectl",
			cmd:     "kubectl port-forward [::1]:8080:80",
			wantTag: "k8s-proxy",
			wantCat: CategoryContainer,
		},
		{
			name:    "port-forward with 8080:80 only and no target",
			port:    8080,
			proc:    "kubectl",
			cmd:     "kubectl port-forward 8080:80",
			wantTag: "k8s-proxy",
			wantCat: CategoryContainer,
		},
		{
			name:    "kubectl process with empty cmdline keeps k8s-proxy",
			port:    8080,
			proc:    "kubectl.exe",
			cmd:     "",
			wantTag: "k8s-proxy",
			wantCat: CategoryContainer,
		},
		{
			name:    "end of flags separator before target",
			port:    8080,
			proc:    "kubectl",
			cmd:     "kubectl -n core port-forward -- svc/auth 8080:80",
			wantTag: "k8s: svc/auth (core)",
			wantCat: CategoryContainer,
		},
		{
			name:    "empty namespace flag does not render empty parens",
			port:    8080,
			proc:    "kubectl",
			cmd:     "kubectl -n= port-forward svc/api 8080:80",
			wantTag: "k8s: svc/api",
			wantCat: CategoryContainer,
		},
		{
			name:    "dangling -n flag at end does not panic",
			port:    8080,
			proc:    "kubectl",
			cmd:     "kubectl port-forward svc/api 8080:80 -n",
			wantTag: "k8s: svc/api",
			wantCat: CategoryContainer,
		},
		{
			name:    "token value literally named port-forward before proxy does not trigger port-forward",
			port:    8001,
			proc:    "kubectl",
			cmd:     "kubectl --token port-forward proxy --port=8001",
			wantTag: "k8s-proxy",
			wantCat: CategoryContainer,
		},
		{
			name:     "system flag still overrides kubectl",
			port:     8080,
			proc:     "kubectl.exe",
			cmd:      "kubectl port-forward svc/api 8080:80",
			isSystem: true,
			wantTag:  "System",
			wantCat:  CategorySystem,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tag, cat := Classify(tc.port, tc.proc, tc.cmd, tc.isSystem)
			if tag != tc.wantTag || cat != tc.wantCat {
				t.Fatalf("Classify(%d, %q, %q, %v) = (%q, %q), want (%q, %q)",
					tc.port, tc.proc, tc.cmd, tc.isSystem, tag, cat, tc.wantTag, tc.wantCat)
			}
		})
	}
}

func TestClassifyKubectlSensitiveFlagsNoLeak(t *testing.T) {
	secrets := []string{
		"supersecret",
		"tok-space-val",
		"/secret/kubeconfig.yaml",
		"/secret/client.key",
		"/secret/client.crt",
		"/secret/ca.crt",
		"hunter2-pass",
		"admin-user-secret",
		"impersonate-alice",
		"impersonate-grp",
		"secret-ctx",
		"secret-cluster",
		"secret-kube-user",
		"https://secret-server.internal:6443",
		"https://short-server.internal:6443",
		"10.10.10.10",
		"45s",
	}

	cases := []struct {
		name    string
		cmd     string
		wantTag string
	}{
		{
			name:    "equals form sensitive and value flags",
			cmd:     "kubectl port-forward deployment/web-app 3000:80 --namespace=staging --token=supersecret --kubeconfig=/secret/kubeconfig.yaml --client-key=/secret/client.key --client-certificate=/secret/client.crt --certificate-authority=/secret/ca.crt --password=hunter2-pass --username=admin-user-secret --as=impersonate-alice --as-group=impersonate-grp --context=secret-ctx --cluster=secret-cluster --user=secret-kube-user --server=https://secret-server.internal:6443 -s=https://short-server.internal:6443 --address=10.10.10.10 --pod-running-timeout=45s",
			wantTag: "k8s: deploy/web-app (staging)",
		},
		{
			name:    "space-separated sensitive and value flags before target",
			cmd:     "kubectl --token tok-space-val --kubeconfig /secret/kubeconfig.yaml --client-key /secret/client.key --client-certificate /secret/client.crt --certificate-authority /secret/ca.crt --password hunter2-pass --username admin-user-secret --as impersonate-alice --as-group impersonate-grp --context secret-ctx --cluster secret-cluster --user secret-kube-user --server https://secret-server.internal:6443 -s https://short-server.internal:6443 port-forward --address 10.10.10.10 --pod-running-timeout 45s svc/api 8080:80",
			wantTag: "k8s: svc/api",
		},
		{
			name:    "sensitive flags with no target must not leak into target",
			cmd:     "kubectl port-forward --token tok-space-val --kubeconfig /secret/kubeconfig.yaml --password hunter2-pass :8080",
			wantTag: "k8s-proxy",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tag, cat := Classify(8080, "kubectl", tc.cmd, false)
			if tag != tc.wantTag || cat != CategoryContainer {
				t.Fatalf("got (%q, %q), want (%q, %q)", tag, cat, tc.wantTag, CategoryContainer)
			}
			for _, sec := range secrets {
				if strings.Contains(tag, sec) {
					t.Fatalf("tag %q leaked sensitive flag value %q", tag, sec)
				}
			}
		})
	}
}

func TestClassifyKubectlResourceShortening(t *testing.T) {
	tests := []struct {
		input   string
		wantTag string
	}{
		{input: "service/postgres", wantTag: "k8s: svc/postgres"},
		{input: "services/PostgresMain", wantTag: "k8s: svc/PostgresMain"},
		{input: "Service/MyApi", wantTag: "k8s: svc/MyApi"},
		{input: "SERVICES/Api-V2", wantTag: "k8s: svc/Api-V2"},
		{input: "deployment/web-app", wantTag: "k8s: deploy/web-app"},
		{input: "deployments/WebApp", wantTag: "k8s: deploy/WebApp"},
		{input: "Deployment/BackendApi", wantTag: "k8s: deploy/BackendApi"},
		{input: "statefulset/db", wantTag: "k8s: sts/db"},
		{input: "statefulsets/KafkaBroker", wantTag: "k8s: sts/KafkaBroker"},
		{input: "StatefulSet/PrimaryDB", wantTag: "k8s: sts/PrimaryDB"},
		{input: "replicaset/web-rs", wantTag: "k8s: rs/web-rs"},
		{input: "replicasets/WorkerRS", wantTag: "k8s: rs/WorkerRS"},
		{input: "ReplicaSet/FrontendRS", wantTag: "k8s: rs/FrontendRS"},
		{input: "pods/redis-0", wantTag: "k8s: pod/redis-0"},
		{input: "PODS/RedisCache-0", wantTag: "k8s: pod/RedisCache-0"},
		{input: "Pod/SinglePod", wantTag: "k8s: pod/SinglePod"},
	}

	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			tag, cat := Classify(8080, "kubectl", "kubectl port-forward "+tc.input+" 8080:80", false)
			if tag != tc.wantTag || cat != CategoryContainer {
				t.Fatalf("got (%q, %q), want (%q, %q)", tag, cat, tc.wantTag, CategoryContainer)
			}
		})
	}
}

func TestClassifyKubectlFalsePositives(t *testing.T) {
	tests := []struct {
		name    string
		port    uint32
		proc    string
		cmd     string
		wantTag string
		wantCat Category
	}{
		{
			name:    "node with --k8s-hint is not kubectl",
			port:    4567,
			proc:    "node",
			cmd:     "node server.js --k8s-hint",
			wantTag: "Node.js",
			wantCat: CategoryRuntime,
		},
		{
			name:    "custom app with --k8s-hint is not kubectl",
			port:    4567,
			proc:    "my-helper",
			cmd:     "my-helper --k8s-hint --port 4567",
			wantTag: "",
			wantCat: CategoryOther,
		},
		{
			name:    "node script in directory named kubectl with port-forward args is still Node.js",
			port:    4567,
			proc:    "node.exe",
			cmd:     "node.exe /srv/kubectl/server.js port-forward svc/api 8080:80",
			wantTag: "Node.js",
			wantCat: CategoryRuntime,
		},
		{
			name:    "kubectl plugin binary is not plain kubectl",
			port:    4567,
			proc:    "kubectl-argo-rollouts",
			cmd:     "kubectl-argo-rollouts dashboard --port 4567",
			wantTag: "",
			wantCat: CategoryOther,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tag, cat := Classify(tc.port, tc.proc, tc.cmd, false)
			if tag != tc.wantTag || cat != tc.wantCat {
				t.Fatalf("Classify(%d, %q, %q, false) = (%q, %q), want (%q, %q)",
					tc.port, tc.proc, tc.cmd, tag, cat, tc.wantTag, tc.wantCat)
			}
		})
	}
}

func TestClassifyNonDockerContainerRuntimes(t *testing.T) {
	runtimes := []string{"orbstack", "podman", "limactl", "colima", "gvproxy", "rootlesskit"}
	for _, proc := range runtimes {
		t.Run(proc, func(t *testing.T) {
			_, cat := Classify(8080, proc, proc+" start", false)
			if cat != CategoryContainer {
				t.Fatalf("Classify(%q) category = %q, want %q", proc, cat, CategoryContainer)
			}
			if !IsContainerHostName(proc) {
				t.Fatalf("IsContainerHostName(%q) = false, want true", proc)
			}
		})
	}
}
