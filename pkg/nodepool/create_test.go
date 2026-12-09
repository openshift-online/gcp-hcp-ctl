package nodepool

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	gcpv1 "github.com/openshift-online/gecko/platform-api/api/public/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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
		if err := valid().validate(); err != nil {
			t.Errorf("expected no error, got %v", err)
		}
	})

	t.Run("When version is empty it should error", func(t *testing.T) {
		o := valid()
		o.version = ""
		if err := o.validate(); err == nil {
			t.Error("expected error for empty version")
		}
	})

	t.Run("When zone is empty it should error", func(t *testing.T) {
		o := valid()
		o.zone = ""
		if err := o.validate(); err == nil {
			t.Error("expected error for empty zone")
		}
	})

	t.Run("When subnet is empty it should error", func(t *testing.T) {
		o := valid()
		o.subnet = ""
		if err := o.validate(); err == nil {
			t.Error("expected error for empty subnet")
		}
	})

	t.Run("When channel group is invalid it should error", func(t *testing.T) {
		o := valid()
		o.channelGroup = "nightly"
		if err := o.validate(); err == nil {
			t.Error("expected error for invalid channel group")
		}
	})

	t.Run("When channel group is empty it should error", func(t *testing.T) {
		o := valid()
		o.channelGroup = ""
		if err := o.validate(); err == nil {
			t.Error("expected error for empty channel group")
		}
	})

	t.Run("When disk type is invalid it should error", func(t *testing.T) {
		o := valid()
		o.diskType = "pd-extreme"
		if err := o.validate(); err == nil {
			t.Error("expected error for invalid disk type")
		}
	})

	t.Run("When replicas is negative it should error", func(t *testing.T) {
		o := valid()
		o.replicas = -1
		if err := o.validate(); err == nil {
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
		name     string
		diskSize string
		invalid  bool
	}{
		{name: "request preview without API client", diskSize: "200"},
		{name: "invalid disk size is still rejected", diskSize: "0", invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", filepath.Join(t.TempDir(), "no-credentials.json"))
			cmd := newCreateCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(io.Discard)
			cmd.SetArgs([]string{"workers", "--dry-run", "--cluster", "my-cluster", "--zone", "us-east1-b", "--subnet", "my-subnet", "--version", "5.0.0", "--replicas", "3", "--instance-type", "n2-standard-8", "--disk-size", tc.diskSize})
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
			if np.Name != "workers" || np.Spec.ClusterID != "my-cluster" || np.Spec.NodeCount == nil || *np.Spec.NodeCount != 3 || np.Spec.Platform.GCP.MachineType != "n2-standard-8" || np.Spec.Platform.GCP.DiskSizeGB != 200 || np.Spec.Platform.GCP.Zone != "us-east1-b" || np.Spec.Platform.GCP.Subnet != "my-subnet" {
				t.Fatalf("unexpected node-pool request: %+v", np)
			}
		})
	}
}

func TestCreateResolvesMinorVersion(t *testing.T) {
	release := func(name, channel string) gcpv1.Version {
		return gcpv1.Version{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: gcpv1.VersionSpec{ChannelGroups: []string{channel}}}
	}
	stable := []gcpv1.Version{release("5.0.3", "stable"), release("5.0.4", "stable"), release("5.0.10", "stable")}
	for _, tc := range []struct {
		name, requested, channel, controlPlane, observed, want, wantErr string
		releases                                                        []gcpv1.Version
		failPath                                                        string
		dryRun                                                          bool
	}{
		{name: "installing control plane bounds the patch", requested: "5.0", controlPlane: "5.0.4", releases: stable, want: "5.0.4"},
		{name: "observed version wins during a control plane upgrade", requested: "5.0", controlPlane: "5.0.10", observed: "5.0.3", releases: stable, want: "5.0.3"},
		{name: "older minor selects numeric newest patch", requested: "5.0", controlPlane: "5.1.0", releases: stable, want: "5.0.10"},
		{name: "requested channel is respected", requested: "5.0", controlPlane: "5.0.4", releases: []gcpv1.Version{release("5.0.3", "stable"), release("5.0.4", "candidate")}, want: "5.0.3"},
		{name: "candidate prereleases remain eligible", requested: "5.1", channel: "candidate", controlPlane: "5.1.0-ec.10", releases: []gcpv1.Version{release("5.1.0-ec.9", "candidate"), release("5.1.0-ec.10", "candidate"), release("5.1.0", "candidate")}, want: "5.1.0-ec.10"},
		{name: "malformed catalog entries are ignored", requested: "5.0", controlPlane: "5.0.4", releases: []gcpv1.Version{release("5.0.invalid", "stable"), release("5.0.4", "stable")}, want: "5.0.4"},
		{name: "minor dry run resolves without creating", requested: "5.0", controlPlane: "5.0.4", releases: stable, want: "5.0.4", dryRun: true},
		{name: "exact release remains unchanged", requested: "5.0.3", want: "5.0.3"},
		{name: "exact prerelease remains unchanged", requested: "5.1.0-ec.9", channel: "candidate", want: "5.1.0-ec.9"},
		{name: "unresolved control plane waits", requested: "5.0", controlPlane: "5.0", releases: stable, wantErr: "does not yet have a resolved exact version"},
		{name: "missing control plane version waits", requested: "5.0", releases: stable, wantErr: "does not yet have a resolved exact version"},
		{name: "no eligible patch is refused", requested: "5.0", controlPlane: "5.0.2", releases: stable, wantErr: "at or below control-plane version"},
		{name: "wrong channel is refused", requested: "5.0", channel: "candidate", controlPlane: "5.0.4", releases: stable, wantErr: "not available in channel group"},
		{name: "empty catalog is refused", requested: "5.0", controlPlane: "5.0.4", wantErr: "not supported"},
		{name: "parent read errors are preserved", requested: "5.0", failPath: "/apis/gcp.managed.openshift.io/v1/namespaces/my-project/clusters/my-cluster", wantErr: "permission denied"},
		{name: "catalog errors are preserved", requested: "5.0", controlPlane: "5.0.4", failPath: "/apis/gcp.managed.openshift.io/v1/versions", wantErr: "permission denied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			channel := tc.channel
			if channel == "" {
				channel = "stable"
			}
			posts := 0
			err, out, stderr := executeNodepoolServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == tc.failPath {
					w.WriteHeader(http.StatusForbidden)
					_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","message":"private server details"}`))
					return
				}
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/apis/gcp.managed.openshift.io/v1/namespaces/my-project/clusters/my-cluster":
					if tc.requested == tc.want {
						t.Error("exact request unnecessarily reads the parent")
					}
					cluster := gcpv1.Cluster{TypeMeta: metav1.TypeMeta{APIVersion: gcpv1.GroupVersion.String(), Kind: "Cluster"}, Spec: gcpv1.ClusterSpec{Release: gcpv1.ClusterReleaseSpec{Version: tc.controlPlane}}}
					if tc.observed != "" {
						cluster.Status.HostedClusterResult = &gcpv1.HostedClusterResult{Version: tc.observed}
					}
					_ = json.NewEncoder(w).Encode(cluster)
				case r.Method == http.MethodGet && r.URL.Path == "/apis/gcp.managed.openshift.io/v1/versions":
					_ = json.NewEncoder(w).Encode(gcpv1.VersionList{TypeMeta: metav1.TypeMeta{APIVersion: gcpv1.GroupVersion.String(), Kind: "VersionList"}, Items: tc.releases})
				case r.Method == http.MethodPost && r.URL.Path == "/apis/gcp.managed.openshift.io/v1/namespaces/my-project/nodepools":
					posts++
					var pool gcpv1.NodePool
					if err := json.NewDecoder(r.Body).Decode(&pool); err != nil {
						t.Error(err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					// Reproduce the API's exact-version schema: the old CLI sent
					// the minor literally and received "invalid request".
					if len(strings.Split(pool.Spec.Release.Version, ".")) < 3 {
						w.WriteHeader(http.StatusUnprocessableEntity)
						_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Invalid"}`))
						return
					}
					if pool.Spec.Release.Version != tc.want || pool.Spec.Release.ChannelGroup != channel {
						t.Errorf("posted release = %+v, want version %q and channel %q", pool.Spec.Release, tc.want, channel)
					}
					_ = json.NewEncoder(w).Encode(pool)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusInternalServerError)
				}
			}), "create", "workers", "--cluster", "my-cluster", "--zone", "us-central1-a", "--subnet", "my-subnet", "--version", tc.requested, "--channel-group", channel, "--dry-run="+fmt.Sprint(tc.dryRun), "-o", "json")
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || posts != 0 || out != "" {
					t.Fatalf("error=%v posts=%d output=%q, want %q before any create", err, posts, out, tc.wantErr)
				}
				if strings.Contains(err.Error()+stderr, "private server details") {
					t.Fatal("raw server error leaked")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			wantPosts := 1
			if tc.dryRun {
				wantPosts = 0
			}
			if posts != wantPosts {
				t.Fatalf("POSTs = %d, want %d", posts, wantPosts)
			}
			var pool gcpv1.NodePool
			if err := json.Unmarshal([]byte(out), &pool); err != nil {
				t.Fatal(err)
			}
			if pool.Spec.Release.Version != tc.want {
				t.Fatalf("output version = %q, want %q", pool.Spec.Release.Version, tc.want)
			}
		})
	}
}

func TestCreateRejectsInvalidVersionsBeforeRequests(t *testing.T) {
	for _, version := range []string{"", "5", "05.0", "5.00", "5.0.", "v5.0.4", "5.0.4+build", " 5.0.4", "5.0.4 "} {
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
