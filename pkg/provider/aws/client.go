// Package aws is the AWS implementation of the load-balancer provider seam:
// SDK clients, load-balancer lifecycle, backend-pool tuning, and health observation.
//
// Everything cloud-specific in the suite lives here. The engine (pkg/lbtest) and the
// specs (test/e2e) must not import an AWS SDK package.
package aws

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	"github.com/aws/aws-sdk-go-v2/config"
	ec2 "github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	elb "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancing"
	elbv2 "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/kubernetes/test/e2e/framework"

	"github.com/mtulio/k8s-e2e-cloud-provider-loadbalancer/pkg/clientutil"
)

// loadAWSConfig loads the default AWS SDK configuration.
//
// The region is taken from the cluster's Infrastructure object and forced onto the
// client, falling back to the ambient config region only when that is itself a valid
// region. CI environments frequently export a non-region value in AWS_REGION (for
// example a lease identifier), and silently talking to the wrong region produces
// results that look plausible and are wrong.
func loadAWSConfig(ctx context.Context) (aws.Config, error) {
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return aws.Config{}, fmt.Errorf("unable to load AWS config: %w", err)
	}

	region, err := clientutil.GetRegionFromInfrastructure(ctx)
	if err == nil {
		cfg.Region = region
	} else if !clientutil.AWSRegionPattern.MatchString(cfg.Region) {
		return aws.Config{}, fmt.Errorf("AWS region %q is not valid and failed to get region from Infrastructure: %w", cfg.Region, err)
	}

	framework.Logf("AWS config loaded: region=%s", cfg.Region)
	return cfg, nil
}

// NewELBv2Client creates an ELBv2 (ALB/NLB) client from ambient credentials.
func NewELBv2Client(ctx context.Context) (*elbv2.Client, error) {
	cfg, err := loadAWSConfig(ctx)
	if err != nil {
		return nil, err
	}

	customRetryer := retry.NewStandard(func(o *retry.StandardOptions) {
		o.MaxAttempts = 10
		o.MaxBackoff = 30 * time.Second
	})

	return elbv2.NewFromConfig(cfg, func(o *elbv2.Options) {
		o.Retryer = customRetryer
	}), nil
}

// NewEC2Client creates an EC2 client from ambient credentials.
func NewEC2Client(ctx context.Context) (*ec2.Client, error) {
	cfg, err := loadAWSConfig(ctx)
	if err != nil {
		return nil, err
	}
	return ec2.NewFromConfig(cfg), nil
}

// NewCLBClient creates an ELB v1 client, for the Classic Load Balancer baseline.
func NewCLBClient(ctx context.Context) (*elb.Client, error) {
	cfg, err := loadAWSConfig(ctx)
	if err != nil {
		return nil, err
	}
	return elb.NewFromConfig(cfg, func(o *elb.Options) {
		o.Retryer = retry.AddWithMaxAttempts(o.Retryer, 5)
	}), nil
}

// GetLoadBalancerFromDNSName finds a load balancer by DNS name, waiting for it to
// appear. Used when the load balancer was created by the cloud controller and only
// its DNS name is known from the Service status.
func GetLoadBalancerFromDNSName(ctx context.Context, elbClient *elbv2.Client, lbDNSName string) (*elbv2types.LoadBalancer, error) {
	var foundLB *elbv2types.LoadBalancer
	framework.Logf("describing load balancers with DNS %s", lbDNSName)

	err := wait.PollUntilContextTimeout(ctx, 5*time.Second, 15*time.Minute, true, func(ctx context.Context) (bool, error) {
		paginator := elbv2.NewDescribeLoadBalancersPaginator(elbClient, &elbv2.DescribeLoadBalancersInput{})
		for paginator.HasMorePages() {
			page, err := paginator.NextPage(ctx)
			if err != nil {
				framework.Logf("transient error describing load balancers (will retry): %v", err)
				return false, nil
			}

			framework.Logf("found %d load balancers in page", len(page.LoadBalancers))
			for i := range page.LoadBalancers {
				if aws.ToString(page.LoadBalancers[i].DNSName) == lbDNSName {
					foundLB = &page.LoadBalancers[i]
					framework.Logf("found load balancer with DNS %s", aws.ToString(foundLB.DNSName))
					return true, nil
				}
			}
		}
		return false, nil
	})

	if err != nil {
		return nil, fmt.Errorf("failed to find load balancer with DNS name %s: %w", lbDNSName, err)
	}

	if foundLB == nil {
		return nil, fmt.Errorf("no load balancer found with DNS name: %s", lbDNSName)
	}

	return foundLB, nil
}

// FindLoadBalancerByDNSName performs a single-attempt lookup by DNS name.
// Returns nil (without error) when there is no such load balancer — used by cleanup
// to tell "already gone" from "lookup failed".
func FindLoadBalancerByDNSName(ctx context.Context, elbClient *elbv2.Client, lbDNSName string) (*elbv2types.LoadBalancer, error) {
	paginator := elbv2.NewDescribeLoadBalancersPaginator(elbClient, &elbv2.DescribeLoadBalancersInput{})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to describe load balancers: %w", err)
		}

		framework.Logf("found %d load balancers in page", len(page.LoadBalancers))
		for i := range page.LoadBalancers {
			if aws.ToString(page.LoadBalancers[i].DNSName) == lbDNSName {
				return &page.LoadBalancers[i], nil
			}
		}
	}
	return nil, nil
}

// GetSecurityGroup retrieves a security group by ID.
func GetSecurityGroup(ctx context.Context, ec2Client *ec2.Client, sgID string) (*ec2types.SecurityGroup, error) {
	framework.Logf("describing security group %s", sgID)
	input := &ec2.DescribeSecurityGroupsInput{
		GroupIds: []string{sgID},
	}

	result, err := ec2Client.DescribeSecurityGroups(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to describe security group %s: %w", sgID, err)
	}

	if len(result.SecurityGroups) == 0 {
		return nil, fmt.Errorf("security group %s not found", sgID)
	}

	return &result.SecurityGroups[0], nil
}

// ─── CLB (Classic Load Balancer / ELB v1) helpers ───────────────────────────

// getCLBByDNSName finds a Classic Load Balancer by its DNS name and returns its
// name, which is what the v1 API takes for subsequent calls.
func getCLBByDNSName(ctx context.Context, elbClient *elb.Client, dnsName string) (string, error) {
	var marker *string
	for {
		input := &elb.DescribeLoadBalancersInput{Marker: marker}
		output, err := elbClient.DescribeLoadBalancers(ctx, input)
		if err != nil {
			return "", fmt.Errorf("describe CLBs: %w", err)
		}
		framework.Logf("found %d CLBs in page", len(output.LoadBalancerDescriptions))
		for _, lb := range output.LoadBalancerDescriptions {
			if aws.ToString(lb.DNSName) == dnsName {
				name := aws.ToString(lb.LoadBalancerName)
				framework.Logf("found CLB %s with DNS %s", name, dnsName)
				return name, nil
			}
		}
		if output.NextMarker == nil {
			break
		}
		marker = output.NextMarker
	}
	return "", fmt.Errorf("CLB with DNS %s not found", dnsName)
}

// GetCLBByDNSNameWithRetry retries getCLBByDNSName until the CLB is found or the
// timeout is reached; CLB provisioning can take several minutes.
func GetCLBByDNSNameWithRetry(ctx context.Context, elbClient *elb.Client, dnsName string) (string, error) {
	var lbName string
	err := wait.PollUntilContextTimeout(ctx, 10*time.Second, 15*time.Minute, true, func(ctx context.Context) (bool, error) {
		name, err := getCLBByDNSName(ctx, elbClient, dnsName)
		if err != nil {
			framework.Logf("CLB not found yet: %v", err)
			return false, nil
		}
		lbName = name
		return true, nil
	})
	return lbName, err
}

// ec2IsNotFoundError reports whether an EC2 error means "the resource is gone".
func ec2IsNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	errMsg := err.Error()
	return strings.Contains(errMsg, "InvalidGroup.NotFound") ||
		strings.Contains(errMsg, "InvalidGroupId.NotFound") ||
		strings.Contains(errMsg, "InvalidGroup.Malformed")
}
