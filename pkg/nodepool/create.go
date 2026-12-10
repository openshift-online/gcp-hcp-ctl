package nodepool

import (
	"fmt"
	"strings"

	"github.com/openshift-online/gcp-hcp-ctl/pkg/output"
	gcpv1 "github.com/openshift-online/gecko/platform-api/api/public/v1"
	"github.com/spf13/cobra"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	utilversion "k8s.io/apimachinery/pkg/util/version"
)

type createOptions struct {
	clusterRef   string
	replicas     int32
	instanceType string
	diskSize     int64
	diskType     string
	zone         string
	subnet       string
	version      string
	channelGroup string
	outputFmt    string
	dryRun       bool
}

func newCreateCmd() *cobra.Command {
	opts := &createOptions{}

	cmd := &cobra.Command{
		Use:   "create <nodepool-name>",
		Short: "Create a nodepool",
		Long: `Create a nodepool in a cluster via the platform API server.

Omit --version to inherit and pin the cluster's exact resolved version.
If supplied, --version must be a complete release such as 5.0.4 or
5.1.0-ec.3. The requested version is preserved; later cluster upgrades do
not change the pinned nodepool target.

With --dry-run, print the proposed request without connecting to the platform.
The requested version is preserved; the platform fills an omitted version
after creation. Text output includes a banner and JSON; -o json or -o yaml
emits only the resource.

  osd nodepool create my-nodepool --cluster my-cluster \
    --zone us-central1-a --subnet my-subnet --replicas 2
  osd nodepool create workers --cluster my-cluster \
    --zone us-central1-a --subnet my-subnet --version 5.0.4 \
    --replicas 3 --instance-type n2-standard-8 --disk-size 200
  osd nodepool create workers --cluster my-cluster \
    --zone us-central1-a --subnet my-subnet \
    --replicas 2 --version 5.1.0-ec.3 --channel-group candidate`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return fmt.Errorf("nodepool name is required\n\nUsage: %s", cmd.UseLine())
			}
			return cobra.ExactArgs(1)(cmd, args)
		},
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return opts.run(cmd, args[0])
		},
	}

	cmd.Flags().StringVar(&opts.clusterRef, "cluster", "", "Cluster name (required)")
	cmd.Flags().Int32Var(&opts.replicas, "replicas", 2, "Number of replicas")
	cmd.Flags().StringVar(&opts.instanceType, "instance-type", "n2-standard-4", "GCE machine type")
	cmd.Flags().Int64Var(&opts.diskSize, "disk-size", 100, "Boot disk size in GB")
	cmd.Flags().StringVar(&opts.diskType, "disk-type", "pd-balanced", "Boot disk type: pd-standard, pd-ssd, pd-balanced")
	cmd.Flags().StringVar(&opts.zone, "zone", "", "GCP zone")
	cmd.Flags().StringVar(&opts.subnet, "subnet", "", "GCP subnet name")
	cmd.Flags().StringVar(&opts.version, "version", "", "Exact OCP release version, e.g. 5.0.4 (defaults to the cluster version)")
	cmd.Flags().StringVar(&opts.channelGroup, "channel-group", "stable", "Channel group: stable, fast, candidate, eus")
	cmd.Flags().BoolVar(&opts.dryRun, "dry-run", false, "Preview without creating; honors --output")
	cmd.Flags().StringVarP(&opts.outputFmt, "output", "o", "text", "Output format: text, json, yaml")

	_ = cmd.MarkFlagRequired("cluster")
	_ = cmd.MarkFlagRequired("zone")
	_ = cmd.MarkFlagRequired("subnet")

	return cmd
}

func (o *createOptions) run(cmd *cobra.Command, npName string) error {
	if err := o.validate(cmd.Flags().Changed("version")); err != nil {
		return err
	}

	if o.dryRun {
		pool := o.buildNodePool(npName)
		switch output.ParseFormat(o.outputFmt) {
		case output.FormatJSON:
			return output.PrintJSON(cmd.OutOrStdout(), pool)
		case output.FormatYAML:
			return output.PrintResourceYAML(cmd.OutOrStdout(), pool)
		default:
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Dry run — would POST this payload:"); err != nil {
				return err
			}
			return output.PrintJSON(cmd.OutOrStdout(), pool)
		}
	}

	client := clientFromCmd(cmd)
	ctx := cmd.Context()
	ns := client.Namespace()

	created, err := client.NodePools().Create(ctx, ns, o.buildNodePool(npName))
	if err != nil {
		return fmt.Errorf("creating nodepool: %w", err)
	}

	return printNodePool(cmd.OutOrStdout(), created, "", o.outputFmt)
}

// validate checks the create options against constraints the platform-api-server
// enforces, surfacing friendly errors before the request is sent.
func (o *createOptions) validate(versionProvided bool) error {
	switch o.diskType {
	case "pd-standard", "pd-ssd", "pd-balanced":
	default:
		return fmt.Errorf("--disk-type must be one of: pd-standard, pd-ssd, pd-balanced")
	}
	if o.diskSize <= 0 {
		return fmt.Errorf("--disk-size must be greater than 0")
	}
	if o.replicas < 0 {
		return fmt.Errorf("--replicas must be non-negative")
	}
	if o.zone == "" {
		return fmt.Errorf("--zone is required")
	}
	if o.subnet == "" {
		return fmt.Errorf("--subnet is required")
	}
	switch o.channelGroup {
	case "stable", "fast", "candidate", "eus":
	default:
		return fmt.Errorf("--channel-group must be one of: stable, fast, candidate, eus")
	}
	// Gecko inherits the cluster version when version is omitted.
	if versionProvided {
		parsed, err := utilversion.ParseSemantic(o.version)
		if err != nil || parsed.String() != o.version || strings.Contains(o.version, "+") {
			return fmt.Errorf("--version must be a complete canonical semantic version without a v prefix or build metadata")
		}
		// Inspect digits as strings because the parser's integer conversion can overflow.
		for _, identifier := range strings.Split(parsed.PreRelease(), ".") {
			if len(identifier) > 1 && identifier[0] == '0' && strings.Trim(identifier, "0123456789") == "" {
				return fmt.Errorf("--version numeric prerelease identifiers must not have leading zeros")
			}
		}
	}
	return nil
}

// buildNodePool assembles the NodePool object sent to the platform-api-server.
func (o *createOptions) buildNodePool(npName string) *gcpv1.NodePool {
	nodePool := &gcpv1.NodePool{
		TypeMeta: metav1.TypeMeta{
			APIVersion: gcpv1.GroupVersion.String(),
			Kind:       "NodePool",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name: npName,
		},
		Spec: gcpv1.NodePoolSpec{
			ClusterID: o.clusterRef,
			NodeCount: &o.replicas,
			Platform: gcpv1.NodePoolPlatformSpec{
				Type: "GCP",
				GCP: &gcpv1.GCPNodePoolPlatform{
					MachineType: o.instanceType,
					DiskSizeGB:  o.diskSize,
					DiskType:    o.diskType,
					Subnet:      o.subnet,
				},
			},
			Release: gcpv1.NodePoolReleaseSpec{
				Version:      o.version,
				ChannelGroup: o.channelGroup,
			},
		},
	}

	if o.zone != "" {
		nodePool.Spec.Platform.GCP.Zone = o.zone
	}

	return nodePool
}
