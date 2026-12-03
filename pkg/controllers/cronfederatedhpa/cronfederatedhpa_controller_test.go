/*
Copyright 2026 The Karmada Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package cronfederatedhpa

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	controllerruntime "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	autoscalingv1alpha1 "github.com/karmada-io/karmada/pkg/apis/autoscaling/v1alpha1"
)

var testCronFHPAKey = types.NamespacedName{Namespace: "default", Name: "test-cron-fhpa"}

func newTestRule(name string) autoscalingv1alpha1.CronFederatedHPARule {
	return autoscalingv1alpha1.CronFederatedHPARule{
		Name:           name,
		Schedule:       "*/1 * * * *",
		TargetReplicas: new(int32(1)),
	}
}

func newTestCronFHPA(rules ...autoscalingv1alpha1.CronFederatedHPARule) *autoscalingv1alpha1.CronFederatedHPA {
	return &autoscalingv1alpha1.CronFederatedHPA{
		ObjectMeta: metav1.ObjectMeta{Name: testCronFHPAKey.Name, Namespace: testCronFHPAKey.Namespace},
		Spec: autoscalingv1alpha1.CronFederatedHPASpec{
			ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{APIVersion: "apps/v1", Kind: "Deployment", Name: "test-deployment"},
			Rules:          rules,
		},
	}
}

// newTestController builds a controller backed by a fake client. If failStatusUpdates > 0, that many
// status updates fail with a conflict before status updates start to succeed.
func newTestController(t *testing.T, cronFHPA *autoscalingv1alpha1.CronFederatedHPA, failStatusUpdates int) (*CronFHPAController, client.Client) {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, autoscalingv1alpha1.Install(scheme))

	builder := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(cronFHPA).WithObjects(cronFHPA)
	if failStatusUpdates > 0 {
		builder = builder.WithInterceptorFuncs(interceptor.Funcs{
			SubResourceUpdate: func(ctx context.Context, c client.Client, subResourceName string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
				if failStatusUpdates > 0 {
					failStatusUpdates--
					return apierrors.NewConflict(schema.GroupResource{Group: autoscalingv1alpha1.GroupName, Resource: "cronfederatedhpas"}, obj.GetName(), nil)
				}
				return c.SubResource(subResourceName).Update(ctx, obj, opts...)
			},
		})
	}
	fakeClient := builder.Build()

	c := &CronFHPAController{
		Client:        fakeClient,
		EventRecorder: record.NewFakeRecorder(100),
		CronHandler:   NewCronHandler(fakeClient, record.NewFakeRecorder(100)),
	}
	t.Cleanup(func() { c.CronHandler.StopCronFHPAExecutor(testCronFHPAKey.String()) })
	return c, fakeClient
}

func reconcileTestCronFHPA(c *CronFHPAController) error {
	_, err := c.Reconcile(context.TODO(), controllerruntime.Request{NamespacedName: testCronFHPAKey})
	return err
}

func getTestCronFHPA(t *testing.T, c client.Client) *autoscalingv1alpha1.CronFederatedHPA {
	t.Helper()
	cronFHPA := &autoscalingv1alpha1.CronFederatedHPA{}
	require.NoError(t, c.Get(context.TODO(), testCronFHPAKey, cronFHPA))
	return cronFHPA
}

func setTestRules(t *testing.T, c client.Client, rules ...autoscalingv1alpha1.CronFederatedHPARule) {
	t.Helper()
	cronFHPA := getTestCronFHPA(t, c)
	cronFHPA.Spec.Rules = rules
	require.NoError(t, c.Update(context.TODO(), cronFHPA))
}

func historyRuleNames(cronFHPA *autoscalingv1alpha1.CronFederatedHPA) []string {
	var names []string
	for _, history := range cronFHPA.Status.ExecutionHistories {
		names = append(names, history.RuleName)
	}
	return names
}

func TestReconcile_RemoveRule(t *testing.T) {
	ruleA, ruleB := newTestRule("rule-a"), newTestRule("rule-b")
	c, fakeClient := newTestController(t, newTestCronFHPA(ruleA, ruleB), 0)

	require.NoError(t, reconcileTestCronFHPA(c))
	assert.ElementsMatch(t, []string{"rule-a", "rule-b"}, runningRuleNames(c))
	assert.ElementsMatch(t, []string{"rule-a", "rule-b"}, historyRuleNames(getTestCronFHPA(t, fakeClient)))

	setTestRules(t, fakeClient, ruleB)
	require.NoError(t, reconcileTestCronFHPA(c))

	assert.ElementsMatch(t, []string{"rule-b"}, runningRuleNames(c))
	assert.ElementsMatch(t, []string{"rule-b"}, historyRuleNames(getTestCronFHPA(t, fakeClient)))
}

func TestReconcile_RemoveSuspendedRule(t *testing.T) {
	ruleA, ruleB := newTestRule("rule-a"), newTestRule("rule-b")
	ruleA.Suspend = new(true)
	c, fakeClient := newTestController(t, newTestCronFHPA(ruleA, ruleB), 0)

	require.NoError(t, reconcileTestCronFHPA(c))
	// A suspended rule has a history but no executor.
	assert.ElementsMatch(t, []string{"rule-b"}, runningRuleNames(c))
	assert.ElementsMatch(t, []string{"rule-a", "rule-b"}, historyRuleNames(getTestCronFHPA(t, fakeClient)))

	setTestRules(t, fakeClient, ruleB)
	require.NoError(t, reconcileTestCronFHPA(c))

	assert.ElementsMatch(t, []string{"rule-b"}, runningRuleNames(c))
	assert.ElementsMatch(t, []string{"rule-b"}, historyRuleNames(getTestCronFHPA(t, fakeClient)))
}

// The executor is started before the history is written. If writing the history fails, the retried
// reconciliation must write the missing history instead of skipping the already running rule.
func TestReconcile_RepairMissingHistoryOfRunningRule(t *testing.T) {
	ruleA := newTestRule("rule-a")
	c, fakeClient := newTestController(t, newTestCronFHPA(ruleA), 1)

	require.Error(t, reconcileTestCronFHPA(c))
	assert.ElementsMatch(t, []string{"rule-a"}, runningRuleNames(c))
	assert.Empty(t, historyRuleNames(getTestCronFHPA(t, fakeClient)))

	require.NoError(t, reconcileTestCronFHPA(c))

	cronFHPA := getTestCronFHPA(t, fakeClient)
	require.Len(t, cronFHPA.Status.ExecutionHistories, 1)
	assert.Equal(t, "rule-a", cronFHPA.Status.ExecutionHistories[0].RuleName)
	assert.NotNil(t, cronFHPA.Status.ExecutionHistories[0].NextExecutionTime)
	assert.ElementsMatch(t, []string{"rule-a"}, runningRuleNames(c))
}

// A rule whose history was never written must still be stopped once it is removed from the spec.
func TestReconcile_RemoveRunningRuleWithoutHistory(t *testing.T) {
	ruleA, ruleB := newTestRule("rule-a"), newTestRule("rule-b")
	c, fakeClient := newTestController(t, newTestCronFHPA(ruleA), 1)

	require.Error(t, reconcileTestCronFHPA(c))
	assert.ElementsMatch(t, []string{"rule-a"}, runningRuleNames(c))
	assert.Empty(t, historyRuleNames(getTestCronFHPA(t, fakeClient)))

	setTestRules(t, fakeClient, ruleB)
	require.NoError(t, reconcileTestCronFHPA(c))

	assert.ElementsMatch(t, []string{"rule-b"}, runningRuleNames(c))
	assert.ElementsMatch(t, []string{"rule-b"}, historyRuleNames(getTestCronFHPA(t, fakeClient)))
}

// A rule that keeps failing must not keep a removed rule running.
func TestReconcile_RemoveRuleWhileAnotherRuleFails(t *testing.T) {
	ruleA, badRule := newTestRule("rule-a"), newTestRule("bad-rule")
	badRule.TimeZone = new("Invalid/TimeZone")
	c, fakeClient := newTestController(t, newTestCronFHPA(ruleA, badRule), 0)

	require.Error(t, reconcileTestCronFHPA(c))
	assert.ElementsMatch(t, []string{"rule-a"}, runningRuleNames(c))

	setTestRules(t, fakeClient, badRule)
	require.Error(t, reconcileTestCronFHPA(c))

	assert.Empty(t, runningRuleNames(c))
}

func TestReconcile_CronFHPANotFound(t *testing.T) {
	c, fakeClient := newTestController(t, newTestCronFHPA(newTestRule("rule-a")), 0)

	require.NoError(t, reconcileTestCronFHPA(c))
	assert.ElementsMatch(t, []string{"rule-a"}, runningRuleNames(c))

	require.NoError(t, fakeClient.Delete(context.TODO(), getTestCronFHPA(t, fakeClient)))
	require.NoError(t, reconcileTestCronFHPA(c))

	assert.Empty(t, runningRuleNames(c))
}

func runningRuleNames(c *CronFHPAController) []string {
	return c.CronHandler.RuleExecutorNames(testCronFHPAKey.String()).UnsortedList()
}
