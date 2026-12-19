//go:build e2e

package e2e

import (
	"fmt"
	"os/exec"
	"strings"

	. "github.com/onsi/gomega"

	"github.com/adlisamy/kube-tenant-operator/test/utils"
)

// Child object names, duplicated from internal/tenant on purpose: the e2e suite tests the
// deployed binary from the outside, so a renamed constant must break this test.
const (
	quotaName         = "tenant-quota"
	limitRangeName    = "tenant-defaults"
	networkPolicyName = "tenant-isolation"
)

// tenantManifest renders a Tenant with Argo CD and Vault left disabled (their zero value).
func tenantManifest(name, deletionPolicy string, pods int, envs ...string) string {
	return fmt.Sprintf(`apiVersion: platform.learn.dev/v1alpha1
kind: Tenant
metadata:
  name: %s
spec:
  owners:
    - kind: Group
      name: %s-admins
  environments: [%s]
  namespaceDeletionPolicy: %s
  quota:
    cpu: "1"
    memory: 1Gi
    pods: %d
`, name, name, strings.Join(envs, ", "), deletionPolicy, pods)
}

// kubectl runs kubectl and returns its combined output.
func kubectl(args ...string) (string, error) {
	return utils.Run(exec.Command("kubectl", args...))
}

// kubectlApply pipes a manifest to kubectl apply -f -.
func kubectlApply(manifest string) error {
	cmd := exec.Command("kubectl", "apply", "-f", "-")
	cmd.Stdin = strings.NewReader(manifest)
	_, err := utils.Run(cmd)
	return err
}

// tenantCondition returns the status of one condition, or "" when it is not set yet.
func tenantCondition(g Gomega, name, conditionType string) string {
	out, err := kubectl("get", "tenant", name, "-o",
		fmt.Sprintf(`jsonpath={.status.conditions[?(@.type=="%s")].status}`, conditionType))
	g.Expect(err).NotTo(HaveOccurred())
	return out
}

// jsonpath reads one field of an object; namespace may be empty for cluster-scoped objects.
func jsonpath(g Gomega, namespace, resource, path string) string {
	args := []string{"get", resource, "-o", "jsonpath=" + path}
	if namespace != "" {
		args = append(args, "-n", namespace)
	}
	out, err := kubectl(args...)
	g.Expect(err).NotTo(HaveOccurred(), resource)
	return out
}

// notFound reports whether kubectl get fails with NotFound, which is the only error we accept.
func notFound(g Gomega, namespace, resource string) bool {
	args := []string{"get", resource}
	if namespace != "" {
		args = append(args, "-n", namespace)
	}
	out, err := kubectl(args...)
	if err == nil {
		return false
	}
	g.Expect(out + err.Error()).To(ContainSubstring("NotFound"))
	return true
}

// expectChildren checks that every per-namespace object exists and is controlled by the Tenant.
func expectChildren(g Gomega, tenant, namespace string) {
	g.Expect(jsonpath(g, "", "namespace/"+namespace, "{.metadata.labels.platform\\.learn\\.dev/tenant}")).
		To(Equal(tenant))
	for _, resource := range []string{
		"resourcequota/" + quotaName,
		"limitrange/" + limitRangeName,
		"networkpolicy/" + networkPolicyName,
	} {
		owner := jsonpath(g, namespace, resource,
			`{.metadata.ownerReferences[?(@.controller==true)].kind}/{.metadata.ownerReferences[?(@.controller==true)].name}`)
		g.Expect(owner).To(Equal("Tenant/"+tenant), resource)
	}
}
