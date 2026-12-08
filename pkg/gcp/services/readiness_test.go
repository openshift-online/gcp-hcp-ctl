package services

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/api/option"
)

func TestCheckReadiness(t *testing.T) {
	for _, tc := range []struct {
		name, state, wantErr     string
		billing, disabledAPI     bool
		projectCode, billingCode int
	}{
		{name: "active project with billing and required APIs", state: "ACTIVE", billing: true},
		{name: "inactive project", state: "DELETE_REQUESTED", billing: true, wantErr: "not ACTIVE"},
		{name: "billing disabled", state: "ACTIVE", wantErr: "billing is not enabled"},
		{name: "project status unreadable", projectCode: 403, wantErr: "cannot verify project status"},
		{name: "billing unreadable", state: "ACTIVE", billingCode: 403, wantErr: "cannot verify project billing"},
		{name: "required API disabled", state: "ACTIVE", billing: true, disabledAPI: true, wantErr: "dns.googleapis.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			states := allEnabledStates()
			if tc.disabledAPI {
				states["dns.googleapis.com"] = "DISABLED"
			}
			serviceHandler := serviceStateHandler(t, states)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Errorf("readiness attempted a write: %s %s", r.Method, r.URL.Path)
					http.Error(w, "unexpected write", 405)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.HasSuffix(r.URL.Path, "/billingInfo"):
					if tc.billingCode != 0 {
						w.WriteHeader(tc.billingCode)
						_, _ = w.Write([]byte(`{"error":{"code":403,"message":"denied"}}`))
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]bool{"billingEnabled": tc.billing})
				case strings.HasSuffix(r.URL.Path, "/services:batchGet"):
					serviceHandler(w, r)
				case r.URL.Path == "/v1/projects/test-project":
					if tc.projectCode != 0 {
						w.WriteHeader(tc.projectCode)
						_, _ = w.Write([]byte(`{"error":{"code":403,"message":"denied"}}`))
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]string{"lifecycleState": tc.state})
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(server.Close)
			opts := []option.ClientOption{option.WithEndpoint(server.URL), option.WithHTTPClient(server.Client())}
			client, err := NewClient(t.Context(), "test-project", opts...)
			if err != nil {
				t.Fatal(err)
			}
			err = client.CheckReadiness(t.Context(), opts...)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want %q", err, tc.wantErr)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCheckReadinessReport(t *testing.T) {
	for _, tc := range []struct {
		name                             string
		state                            string
		billing, disabledAPI             bool
		projectCode, billingCode         int
		wantOK                           bool
		wantProjectPass, wantBillingPass bool
		wantProjectContains              string
		wantBillingContains              string
		wantDisabledService              string
	}{
		{
			name: "all pass", state: "ACTIVE", billing: true,
			wantOK: true, wantProjectPass: true, wantBillingPass: true,
			wantProjectContains: "ACTIVE",
		},
		{
			name: "inactive project", state: "DELETE_REQUESTED", billing: true,
			wantBillingPass: true, wantProjectContains: "not ACTIVE",
		},
		{
			name: "billing disabled", state: "ACTIVE",
			wantProjectPass: true, wantBillingContains: "not enabled",
		},
		{
			name: "project 403 strips raw JSON", projectCode: 403,
			wantProjectContains: "cannot verify project status",
		},
		{
			name: "billing 403", state: "ACTIVE", billingCode: 403,
			wantProjectPass: true, wantBillingContains: "cannot verify project billing",
		},
		{
			name: "disabled API", state: "ACTIVE", billing: true, disabledAPI: true,
			wantProjectPass: true, wantBillingPass: true,
			wantDisabledService: "dns.googleapis.com",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			states := allEnabledStates()
			if tc.disabledAPI {
				states["dns.googleapis.com"] = "DISABLED"
			}
			serviceHandler := serviceStateHandler(t, states)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Errorf("readiness attempted a write: %s %s", r.Method, r.URL.Path)
					http.Error(w, "unexpected write", 405)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.HasSuffix(r.URL.Path, "/billingInfo"):
					if tc.billingCode != 0 {
						w.WriteHeader(tc.billingCode)
						_, _ = w.Write([]byte(`{"error":{"code":403,"message":"denied"}}`))
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]bool{"billingEnabled": tc.billing})
				case strings.HasSuffix(r.URL.Path, "/services:batchGet"):
					serviceHandler(w, r)
				case r.URL.Path == "/v1/projects/test-project":
					if tc.projectCode != 0 {
						w.WriteHeader(tc.projectCode)
						_, _ = w.Write([]byte(fmt.Sprintf(`{"error":{"code":%d,"message":"denied"}}`, tc.projectCode)))
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]string{"lifecycleState": tc.state, "projectNumber": "123456789"})
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(server.Close)
			opts := []option.ClientOption{option.WithEndpoint(server.URL), option.WithHTTPClient(server.Client())}
			client, err := NewClient(t.Context(), "test-project", opts...)
			if err != nil {
				t.Fatal(err)
			}
			report, err := client.CheckReadinessReport(t.Context(), opts...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if report.OK() != tc.wantOK {
				t.Fatalf("OK() = %v, want %v; report: project=%+v billing=%+v services=%+v",
					report.OK(), tc.wantOK, report.Project, report.Billing, report.Services)
			}
			if report.Project.Passed != tc.wantProjectPass {
				t.Fatalf("Project.Passed = %v, want %v; detail: %s", report.Project.Passed, tc.wantProjectPass, report.Project.Detail)
			}
			if report.Billing.Passed != tc.wantBillingPass {
				t.Fatalf("Billing.Passed = %v, want %v; detail: %s", report.Billing.Passed, tc.wantBillingPass, report.Billing.Detail)
			}
			if tc.wantProjectContains != "" && !strings.Contains(report.Project.Detail, tc.wantProjectContains) {
				t.Fatalf("Project.Detail %q does not contain %q", report.Project.Detail, tc.wantProjectContains)
			}
			if tc.wantBillingContains != "" && !strings.Contains(report.Billing.Detail, tc.wantBillingContains) {
				t.Fatalf("Billing.Detail %q does not contain %q", report.Billing.Detail, tc.wantBillingContains)
			}
			if tc.wantDisabledService != "" {
				found := false
				for _, s := range report.Services {
					if s.Name == tc.wantDisabledService {
						found = true
						if s.Passed {
							t.Fatalf("service %s should have failed", tc.wantDisabledService)
						}
						if s.Fix == "" {
							t.Fatal("disabled service should have a Fix command")
						}
						if !strings.Contains(s.Fix, "gcloud services enable") {
							t.Fatalf("Fix %q should contain gcloud command", s.Fix)
						}
					}
				}
				if !found {
					t.Fatalf("service %s not found in report", tc.wantDisabledService)
				}
			}
			// Verify no raw JSON Details in any check detail
			for _, check := range []ReadinessCheck{report.Project, report.Billing} {
				if strings.Contains(check.Detail, "@type") || strings.Contains(check.Detail, "googleapis.com/google.rpc") {
					t.Fatalf("raw GCP API JSON in check detail: %s", check.Detail)
				}
			}
		})
	}
}
