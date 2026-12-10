package nodepool

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	gcpv1 "github.com/openshift-online/gecko/platform-api/api/public/v1"
)

func TestCreateOptionsValidate(t *testing.T) {
	valid := func() *createOptions {
		return &createOptions{
			clusterRef:   "my-cluster",
			replicas:     2,
			instanceType: "n2-standard-4",
			diskSize:     100,
			diskType:     "pd-balanced",
			zone:         "us-central1-a",
			subnet:       "cluster-subnet",
			version:      "5.0.0",
			channelGroup: "stable",
		}
	}

	t.Run("When all options are valid it should not error", func(t *testing.T) {
		if err := valid().validate(true); err != nil {
			t.Errorf("expected no error, got %v", err)
		}
	})

	t.Run("When version is omitted it should inherit from the cluster", func(t *testing.T) {
		o := valid()
		o.version = ""
		if err := o.validate(false); err != nil {
			t.Errorf("omitted version must be accepted: %v", err)
		}
	})

	t.Run("When zone is empty it should error", func(t *testing.T) {
		o := valid()
		o.zone = ""
		if err := o.validate(true); err == nil {
			t.Error("expected error for empty zone")
		}
	})

	t.Run("When subnet is empty it should error", func(t *testing.T) {
		o := valid()
		o.subnet = ""
		if err := o.validate(true); err == nil {
			t.Error("expected error for empty subnet")
		}
	})

	t.Run("When channel group is invalid it should error", func(t *testing.T) {
		o := valid()
		o.channelGroup = "nightly"
		if err := o.validate(true); err == nil {
			t.Error("expected error for invalid channel group")
		}
	})

	t.Run("When channel group is empty it should error", func(t *testing.T) {
		o := valid()
		o.channelGroup = ""
		if err := o.validate(true); err == nil {
			t.Error("expected error for empty channel group")
		}
	})

	t.Run("When disk type is invalid it should error", func(t *testing.T) {
		o := valid()
		o.diskType = "pd-extreme"
		if err := o.validate(true); err == nil {
			t.Error("expected error for invalid disk type")
		}
	})

	t.Run("When replicas is negative it should error", func(t *testing.T) {
		o := valid()
		o.replicas = -1
		if err := o.validate(true); err == nil {
			t.Error("expected error for negative replicas")
		}
	})
}

func TestBuildNodePool(t *testing.T) {
	t.Run("When given valid options it should produce a correct NodePool object", func(t *testing.T) {
		o := &createOptions{
			clusterRef:   "my-cluster",
			replicas:     3,
			instanceType: "n2-standard-8",
			diskSize:     200,
			diskType:     "pd-ssd",
			zone:         "us-central1-a",
			subnet:       "projects/my-project/regions/us-central1/subnetworks/cluster-subnet",
			version:      "5.0.0",
			channelGroup: "candidate",
		}

		np := o.buildNodePool("workers")

		if np.Name != "workers" {
			t.Errorf("expected name 'workers', got %q", np.Name)
		}
		if np.Kind != "NodePool" {
			t.Errorf("expected kind 'NodePool', got %q", np.Kind)
		}
		if np.APIVersion != gcpv1.GroupVersion.String() {
			t.Errorf("expected apiVersion %q, got %q", gcpv1.GroupVersion.String(), np.APIVersion)
		}
		if np.Spec.ClusterID != "my-cluster" {
			t.Errorf("expected clusterID 'my-cluster', got %q", np.Spec.ClusterID)
		}
		if np.Spec.NodeCount == nil || *np.Spec.NodeCount != 3 {
			t.Errorf("expected nodeCount 3, got %v", np.Spec.NodeCount)
		}
		if np.Spec.Platform.Type != "GCP" {
			t.Errorf("expected platform type 'GCP', got %q", np.Spec.Platform.Type)
		}
		if np.Spec.Platform.GCP == nil {
			t.Fatal("expected GCP platform to be non-nil")
		}
		if np.Spec.Platform.GCP.MachineType != "n2-standard-8" {
			t.Errorf("expected machineType 'n2-standard-8', got %q", np.Spec.Platform.GCP.MachineType)
		}
		if np.Spec.Platform.GCP.DiskSizeGB != 200 {
			t.Errorf("expected diskSizeGB 200, got %d", np.Spec.Platform.GCP.DiskSizeGB)
		}
		if np.Spec.Platform.GCP.DiskType != "pd-ssd" {
			t.Errorf("expected diskType 'pd-ssd', got %q", np.Spec.Platform.GCP.DiskType)
		}
		if np.Spec.Platform.GCP.Zone != "us-central1-a" {
			t.Errorf("expected zone 'us-central1-a', got %q", np.Spec.Platform.GCP.Zone)
		}
		if np.Spec.Platform.GCP.Subnet != "projects/my-project/regions/us-central1/subnetworks/cluster-subnet" {
			t.Errorf("expected the selected cluster subnet, got %q", np.Spec.Platform.GCP.Subnet)
		}
		if np.Spec.Release.Version != "5.0.0" {
			t.Errorf("expected version '5.0.0', got %q", np.Spec.Release.Version)
		}
		if np.Spec.Release.ChannelGroup != "candidate" {
			t.Errorf("expected channelGroup 'candidate', got %q", np.Spec.Release.ChannelGroup)
		}
	})

	t.Run("When zone is empty it should leave zone unset", func(t *testing.T) {
		o := &createOptions{
			clusterRef:   "my-cluster",
			replicas:     1,
			instanceType: "n2-standard-4",
			diskSize:     100,
			diskType:     "pd-balanced",
			version:      "5.0.0",
			channelGroup: "stable",
		}

		np := o.buildNodePool("workers")
		if np.Spec.Platform.GCP.Zone != "" {
			t.Errorf("expected empty zone, got %q", np.Spec.Platform.GCP.Zone)
		}
	})
}

func TestFilterNodePoolsByCluster(t *testing.T) {
	pools := []gcpv1.NodePool{
		{Spec: gcpv1.NodePoolSpec{ClusterID: "cluster-a"}},
		{Spec: gcpv1.NodePoolSpec{ClusterID: "cluster-b"}},
		{Spec: gcpv1.NodePoolSpec{ClusterID: "cluster-a"}},
	}

	t.Run("When cluster name is empty it should return all pools", func(t *testing.T) {
		got := filterNodePoolsByCluster(pools, "")
		if len(got) != 3 {
			t.Errorf("expected 3 pools, got %d", len(got))
		}
	})

	t.Run("When cluster name matches it should return only matching pools", func(t *testing.T) {
		got := filterNodePoolsByCluster(pools, "cluster-a")
		if len(got) != 2 {
			t.Errorf("expected 2 pools, got %d", len(got))
		}
		for _, np := range got {
			if np.Spec.ClusterID != "cluster-a" {
				t.Errorf("expected clusterID 'cluster-a', got %q", np.Spec.ClusterID)
			}
		}
	})

	t.Run("When cluster name does not match it should return no pools", func(t *testing.T) {
		got := filterNodePoolsByCluster(pools, "cluster-z")
		if len(got) != 0 {
			t.Errorf("expected 0 pools, got %d", len(got))
		}
	})
}

func TestCreateDryRun(t *testing.T) {
	for _, tc := range []struct {
		name       string
		diskSize   string
		version    string
		versionSet bool
		invalid    bool
	}{
		{name: "exact preview without API client", diskSize: "200", version: "5.0.4"},
		{name: "oversized zero-prefixed numeric prerelease is rejected", diskSize: "200", version: "5.0.4-099999999999999999999999999999", invalid: true},
		{name: "large numeric prerelease is valid", diskSize: "200", version: "5.0.4-99999999999999999999999999999"},
		{name: "zero-prefixed alphanumeric prerelease is valid", diskSize: "200", version: "5.0.4-099999999999999999999999999999a"},
		{name: "single zero prerelease is valid", diskSize: "200", version: "5.0.4-0"},
		{name: "minor-only preview is rejected", diskSize: "200", version: "5.0", invalid: true},
		{name: "inherited preview without API client", diskSize: "200"},
		{name: "explicitly empty version is rejected", diskSize: "200", versionSet: true, invalid: true},
		{name: "invalid disk size is still rejected", diskSize: "0", version: "5.0.4", invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", filepath.Join(t.TempDir(), "no-credentials.json"))
			cmd := newCreateCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(io.Discard)
			args := []string{"workers", "--dry-run", "--cluster", "my-cluster", "--zone", "us-east1-b", "--subnet", "my-subnet", "--replicas", "3", "--instance-type", "n2-standard-8", "--disk-size", tc.diskSize}
			if tc.versionSet || tc.version != "" {
				args = append(args, "--version="+tc.version)
			}
			cmd.SetArgs(args)
			err := cmd.Execute()
			if tc.invalid {
				if err == nil || out.Len() != 0 {
					t.Fatalf("invalid dry run: output=%q error=%v", out.String(), err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			header, body, ok := strings.Cut(out.String(), "\n")
			if !ok || !strings.Contains(header, "would POST") {
				t.Fatalf("missing preview label: %s", out.String())
			}
			var np gcpv1.NodePool
			if err := json.Unmarshal([]byte(body), &np); err != nil {
				t.Fatal(err)
			}
			if np.Spec.Release.Version != tc.version || np.Name != "workers" || np.Spec.ClusterID != "my-cluster" || np.Spec.NodeCount == nil || *np.Spec.NodeCount != 3 || np.Spec.Platform.GCP.MachineType != "n2-standard-8" || np.Spec.Platform.GCP.DiskSizeGB != 200 || np.Spec.Platform.GCP.Zone != "us-east1-b" || np.Spec.Platform.GCP.Subnet != "my-subnet" {
				t.Fatalf("unexpected node-pool request: %+v", np)
			}
		})
	}
}

func TestCreateRejectsInvalidVersionsBeforeRequests(t *testing.T) {
	for _, version := range []string{
		"", "5.0", "5", "05.0", "5.00", "5.0.", "v5.0.4", "5.0.4+build", " 5.0.4", "5.0.4 ",
		"5.0.4-099999999999999999999999999999", "5.0.4-ec.099999999999999999999999999999",
	} {
		t.Run(version, func(t *testing.T) {
			calls := 0
			err, out, _ := executeNodepoolServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls++
				w.WriteHeader(http.StatusInternalServerError)
			}), "create", "workers", "--cluster", "my-cluster", "--zone", "us-central1-a", "--subnet", "my-subnet", "--version", version, "-o", "json")
			if err == nil || !strings.Contains(err.Error(), "--version") || calls != 0 || out != "" {
				t.Fatalf("error=%v calls=%d output=%q, want version validation before any request", err, calls, out)
			}
		})
	}
}

func TestCreateSendsRequestedVersionToPlatform(t *testing.T) {
	for _, version := range []string{"", "5.0.4", "5.1.0-ec.9"} {
		for _, format := range []string{"", "json"} {
			t.Run(version+"/"+format, func(t *testing.T) {
				requests := 0
				args := []string{"create", "workers", "--cluster", "my-cluster", "--zone", "us-central1-a", "--subnet", "my-subnet"}
				if version != "" {
					args = append(args, "--version", version)
				}
				if format != "" {
					args = append(args, "--output", format)
				}
				err, out, stderr := executeNodepoolServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requests++
					if r.Method != http.MethodPost || r.URL.Path != "/apis/gcp.managed.openshift.io/v1/namespaces/my-project/nodepools" {
						t.Errorf("unexpected request: %s %s; create must only POST the NodePool", r.Method, r.URL.Path)
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					var pool gcpv1.NodePool
					if err := json.NewDecoder(r.Body).Decode(&pool); err != nil {
						t.Error(err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					if pool.Spec.Release.Version != version {
						t.Errorf("posted version = %q, want unchanged request %q", pool.Spec.Release.Version, version)
					}
					pool.UID = "server-nodepool-id"
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusCreated)
					_ = json.NewEncoder(w).Encode(pool)
				}), args...)
				if err != nil {
					t.Fatal(err)
				}
				if requests != 1 || stderr != "" {
					t.Fatalf("requests=%d stderr=%q, want exactly one POST and no warnings", requests, stderr)
				}
				if format == "" {
					for _, want := range []string{"Name:            workers\n", "ID:              server-nodepool-id\n", "Cluster:         my-cluster\n"} {
						if !strings.Contains(out, want) {
							t.Errorf("create response missing %q: %s", want, out)
						}
					}
					if strings.Contains(out, "Infra ID:") {
						t.Errorf("unexpected parent Infra ID: %s", out)
					}
					return
				}
				var pool gcpv1.NodePool
				if err := json.Unmarshal([]byte(out), &pool); err != nil {
					t.Fatal(err)
				}
				if pool.UID != "server-nodepool-id" || pool.Spec.Release.Version != version {
					t.Fatalf("unexpected create response: %+v", pool)
				}
			})
		}
	}
}
