package user_pool_client

import (
	"context"
	"errors"
	"testing"

	ackv1alpha1 "github.com/aws-controllers-k8s/runtime/apis/core/v1alpha1"
	ackerr "github.com/aws-controllers-k8s/runtime/pkg/errors"
	ackrequeue "github.com/aws-controllers-k8s/runtime/pkg/requeue"
	acktypes "github.com/aws-controllers-k8s/runtime/pkg/types"
	"github.com/aws/aws-sdk-go-v2/aws"
	svcsdktypes "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	corev1 "k8s.io/api/core/v1"

	svcapitypes "github.com/aws-controllers-k8s/cognitoidentityprovider-controller/apis/v1alpha1"
)

type fakeReconciler struct {
	acktypes.Reconciler
	readValue string
	readErr   error
	writeErr  error
	calls     []string
	written   string
}

func (f *fakeReconciler) SecretValueFromReference(
	_ context.Context, _ *ackv1alpha1.SecretKeyReference,
) (string, error) {
	f.calls = append(f.calls, "read")
	return f.readValue, f.readErr
}

func (f *fakeReconciler) WriteToSecret(_ context.Context, v, _, _, _ string) error {
	f.calls = append(f.calls, "write")
	f.written = v
	return f.writeErr
}

func newExportResource() *resource {
	ko := &svcapitypes.UserPoolClient{}
	ko.Namespace = "default"
	ko.Spec.ClientSecretMode = aws.String("Export")
	ko.Spec.ClientSecret = &ackv1alpha1.SecretKeyReference{
		SecretReference: corev1.SecretReference{Name: "dest"},
		Key:             "clientSecret",
	}
	return &resource{ko: ko}
}

func TestPrepareClientSecretExport(t *testing.T) {
	tests := []struct {
		name      string
		mutate    func(*resource)
		rr        *fakeReconciler
		wantErr   bool
		terminal  bool
		requeue   bool
		wantCalls []string
	}{
		{
			name:      "writes generated value when key is absent",
			rr:        &fakeReconciler{readErr: ackerr.SecretNotFound},
			wantCalls: []string{"read", "write"},
		},
		{
			name:      "writes generated value when key is empty",
			rr:        &fakeReconciler{},
			wantCalls: []string{"read", "write"},
		},
		{
			name:      "refuses to overwrite non-empty key",
			rr:        &fakeReconciler{readValue: "existing"},
			wantErr:   true,
			terminal:  true,
			wantCalls: []string{"read"},
		},
		{
			name:      "missing destination Secret is requeued",
			rr:        &fakeReconciler{readErr: ackerr.SecretNotFound, writeErr: ackerr.SecretNotFound},
			wantErr:   true,
			requeue:   true,
			wantCalls: []string{"read", "write"},
		},
		{
			name:     "only Export mode is accepted",
			mutate:   func(r *resource) { r.ko.Spec.ClientSecretMode = aws.String("Import") },
			rr:       &fakeReconciler{},
			wantErr:  true,
			terminal: true,
		},
		{
			name:     "generateSecret is rejected on new clients",
			mutate:   func(r *resource) { r.ko.Spec.GenerateSecret = aws.Bool(true) },
			rr:       &fakeReconciler{},
			wantErr:  true,
			terminal: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newExportResource()
			if tt.mutate != nil {
				tt.mutate(r)
			}
			rm := &resourceManager{rr: tt.rr}
			value, err := rm.prepareClientSecretExport(context.Background(), r)
			if (err != nil) != tt.wantErr {
				t.Fatalf("unexpected error state: %v", err)
			}
			if tt.terminal {
				var te *ackerr.TerminalError
				if !errors.As(err, &te) {
					t.Fatalf("expected terminal error, got %v", err)
				}
			}
			if tt.requeue {
				var re *ackrequeue.RequeueNeededAfter
				if !errors.As(err, &re) {
					t.Fatalf("expected requeue error, got %v", err)
				}
			}
			if !tt.wantErr && (len(value) != 48 || value != tt.rr.written) {
				t.Fatalf("value %q was not generated and written", value)
			}
			if tt.wantErr && value != "" {
				t.Fatalf("no value expected on error, got %q", value)
			}
			if tt.wantCalls != nil && len(tt.rr.calls) != len(tt.wantCalls) {
				t.Fatalf("calls = %v, want %v", tt.rr.calls, tt.wantCalls)
			}
		})
	}
}

func TestPrepareClientSecretExportNoop(t *testing.T) {
	r := newExportResource()
	r.ko.Spec.ClientSecret = nil
	rm := &resourceManager{rr: &fakeReconciler{}}
	if v, err := rm.prepareClientSecretExport(context.Background(), r); v != "" || err != nil {
		t.Fatalf("expected no-op, got %q, %v", v, err)
	}
}

func TestRecoverClientSecretStatus(t *testing.T) {
	secrets := []svcsdktypes.ClientSecretDescriptorType{{ClientSecretId: aws.String("id-1")}}

	r := newExportResource()
	r.ko.Status.ClientSecretExportedTo = aws.String(clientSecretTarget(r))
	recovered, err := recoverClientSecretStatus(r, secrets)
	if !recovered || err != nil || *r.ko.Status.ClientSecretID != "id-1" {
		t.Fatalf("expected recovery, got %v, %v", recovered, err)
	}

	r = newExportResource()
	r.ko.Status.ClientSecretExportedTo = aws.String(clientSecretTarget(r))
	if _, err := recoverClientSecretStatus(r, append(secrets, secrets[0])); err == nil {
		t.Fatal("expected error when the exported secret is ambiguous")
	}

	// No export recorded: nothing to recover.
	if recovered, _ := recoverClientSecretStatus(newExportResource(), secrets); recovered {
		t.Fatal("unexpected recovery without recorded export")
	}
}
