package services

import (
	"context"
	"fmt"
	"strings"

	"google.golang.org/api/cloudbilling/v1"
	"google.golang.org/api/cloudresourcemanager/v1"
	"google.golang.org/api/option"
)

// ReadinessCheck is a single project-readiness finding.
type ReadinessCheck struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail,omitempty"`
	Fix    string `json:"fix,omitempty"`
}

// ReadinessReport collects all project-readiness checks.
type ReadinessReport struct {
	ProjectID     string           `json:"projectID"`
	ProjectNumber int64            `json:"projectNumber,omitempty"`
	Project       ReadinessCheck   `json:"project"`
	Billing       ReadinessCheck   `json:"billing"`
	Services      []ReadinessCheck `json:"services"`
}

// OK returns true when every check in the report passed.
func (r *ReadinessReport) OK() bool {
	if !r.Project.Passed || !r.Billing.Passed {
		return false
	}
	for _, s := range r.Services {
		if !s.Passed {
			return false
		}
	}
	return true
}

// CheckReadinessReport checks project status, billing and required APIs,
// returning a per-check structured report. It returns a non-nil error only
// when the API clients themselves cannot be constructed (credential issues);
// individual check failures are recorded inside the report.
func (c *Client) CheckReadinessReport(ctx context.Context, opts ...option.ClientOption) (*ReadinessReport, error) {
	opts = append(opts, option.WithScopes(cloudresourcemanager.CloudPlatformScope))
	report := &ReadinessReport{ProjectID: c.projectID}

	crm, err := cloudresourcemanager.NewService(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("creating project reader: %w", err)
	}
	project, err := crm.Projects.Get(c.projectID).Context(ctx).Do()
	switch {
	case err != nil:
		report.Project = ReadinessCheck{Name: "Project status", Detail: fmt.Sprintf("cannot verify project status: %s", humanMessage(err))}
	case project.LifecycleState != "ACTIVE":
		report.Project = ReadinessCheck{Name: "Project status", Detail: fmt.Sprintf("project is not ACTIVE (state %q)", project.LifecycleState)}
	default:
		report.ProjectNumber = project.ProjectNumber
		report.Project = ReadinessCheck{Name: "Project status", Passed: true, Detail: fmt.Sprintf("project is ACTIVE (number %d)", project.ProjectNumber)}
	}

	billing, err := cloudbilling.NewService(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("creating billing reader: %w", err)
	}
	info, err := billing.Projects.GetBillingInfo("projects/" + c.projectID).Context(ctx).Do()
	switch {
	case err != nil:
		report.Billing = ReadinessCheck{Name: "Billing", Detail: fmt.Sprintf("cannot verify project billing: %s", humanMessage(err))}
	case !info.BillingEnabled:
		report.Billing = ReadinessCheck{Name: "Billing", Detail: "billing is not enabled; ask your billing administrator to enable billing"}
	default:
		report.Billing = ReadinessCheck{Name: "Billing", Passed: true, Detail: "billing is enabled"}
	}

	parent := "projects/" + c.projectID
	names := make([]string, 0, len(RequiredServices))
	for _, name := range RequiredServices {
		names = append(names, fmt.Sprintf("%s/services/%s", parent, name))
	}
	resp, err := c.service.Services.BatchGet(parent).Names(names...).Context(ctx).Do()
	if err != nil {
		report.Services = []ReadinessCheck{{Name: "Service Usage API", Detail: humanMessage(err)}}
		return report, nil
	}
	stateByName := make(map[string]string, len(resp.Services))
	for _, svc := range resp.Services {
		stateByName[serviceName(svc.Name)] = svc.State
	}
	for _, name := range RequiredServices {
		check := ReadinessCheck{Name: name}
		if stateByName[name] == stateEnabled {
			check.Passed = true
			check.Detail = name
		} else {
			check.Detail = name + " is not enabled"
			check.Fix = fmt.Sprintf("gcloud services enable %s --project %s", name, c.projectID)
		}
		report.Services = append(report.Services, check)
	}
	return report, nil
}

// CheckReadiness checks project status, billing and required APIs without writes.
func (c *Client) CheckReadiness(ctx context.Context, opts ...option.ClientOption) error {
	report, err := c.CheckReadinessReport(ctx, opts...)
	if err != nil {
		return err
	}
	if !report.OK() {
		var msgs []string
		if !report.Project.Passed {
			msgs = append(msgs, report.Project.Detail)
		}
		if !report.Billing.Passed {
			msgs = append(msgs, report.Billing.Detail)
		}
		for _, s := range report.Services {
			if !s.Passed {
				msgs = append(msgs, s.Name+": "+s.Detail)
			}
		}
		return fmt.Errorf("%s", strings.Join(msgs, "; "))
	}
	return nil
}
