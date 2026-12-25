/*
Copyright 2021 The Karmada Authors.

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

package propagationpolicy

import (
	"context"
	"fmt"
	"net/http"

	admissionv1 "k8s.io/api/admission/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	policyv1alpha1 "github.com/karmada-io/karmada/pkg/apis/policy/v1alpha1"
	"github.com/karmada-io/karmada/pkg/util/validation"
)

// ValidatingAdmission validates PropagationPolicy object when creating/updating/deleting.
type ValidatingAdmission struct {
	Decoder admission.Decoder
}

// Check if our ValidatingAdmission implements necessary interface
var _ admission.Handler = &ValidatingAdmission{}

// Handle implements admission.Handler interface.
// It yields a response to an AdmissionRequest.
func (v *ValidatingAdmission) Handle(_ context.Context, req admission.Request) admission.Response {
	policy := &policyv1alpha1.PropagationPolicy{}

	err := v.Decoder.Decode(req, policy)
	if err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}
	klog.V(2).Infof("Validating PropagationPolicy(%s/%s) for request: %s", req.Namespace, policy.Name, req.Operation)

	var oldPolicy *policyv1alpha1.PropagationPolicy
	if req.Operation == admissionv1.Update {
		oldPolicy = &policyv1alpha1.PropagationPolicy{}
		err = v.Decoder.DecodeRaw(req.OldObject, oldPolicy)
		if err != nil {
			return admission.Errored(http.StatusBadRequest, err)
		}
		if err = v.validateUpdate(policy, oldPolicy); err != nil {
			klog.Error(err)
			return admission.Denied(err.Error())
		}
	}

	if err = v.validatePolicy(policy, oldPolicy, req.Namespace); err != nil {
		klog.Error(err)
		return admission.Denied(err.Error())
	}

	return admission.Allowed("")
}

func (v *ValidatingAdmission) validateUpdate(policy, oldPolicy *policyv1alpha1.PropagationPolicy) error {
	if policy.Spec.SchedulerName != oldPolicy.Spec.SchedulerName {
		err := fmt.Errorf("the schedulerName should not be updated")
		return err
	}

	if policy.Labels[policyv1alpha1.PropagationPolicyPermanentIDLabel] !=
		oldPolicy.Labels[policyv1alpha1.PropagationPolicyPermanentIDLabel] {
		err := fmt.Errorf("label %s is immutable, it can only be set by the system during creation",
			policyv1alpha1.PropagationPolicyPermanentIDLabel)
		return err
	}

	return nil
}

// validatePolicy validates the policy. oldPolicy is nil unless the request is an update.
func (v *ValidatingAdmission) validatePolicy(policy, oldPolicy *policyv1alpha1.PropagationPolicy, namespace string) error {
	if _, exist := policy.Labels[policyv1alpha1.PropagationPolicyPermanentIDLabel]; !exist {
		err := fmt.Errorf("label %s is required, it should be set by the mutating admission webhook during creation",
			policyv1alpha1.PropagationPolicyPermanentIDLabel)
		return err
	}

	var errs field.ErrorList
	if oldPolicy == nil {
		errs = validation.ValidatePropagationSpec(policy.Spec, namespace)
	} else {
		errs = validation.ValidatePropagationSpecUpdate(policy.Spec, oldPolicy.Spec, namespace)
	}
	if len(errs) != 0 {
		return errs.ToAggregate()
	}

	return nil
}
