package user_pool_client

import (
	"errors"
	"testing"

	ackerr "github.com/aws-controllers-k8s/runtime/pkg/errors"
	ackrequeue "github.com/aws-controllers-k8s/runtime/pkg/requeue"
	"github.com/aws/aws-sdk-go-v2/aws"
	smithy "github.com/aws/smithy-go"

	svcapitypes "github.com/aws-controllers-k8s/cognitoidentityprovider-controller/apis/v1alpha1"
)

func TestRequeueOnSecretStillDeleting(t *testing.T) {
	stillDeleting := &smithy.GenericAPIError{
		Code:    "InvalidParameterException",
		Message: "This user pool client's previous Secrets Manager secret is still being deleted. Try again in about a minute.",
	}
	otherInvalid := &smithy.GenericAPIError{Code: "InvalidParameterException", Message: "bad callback URL"}
	plain := errors.New("boom")

	t.Run("still deleting becomes a requeue without the API error", func(t *testing.T) {
		got := requeueOnSecretStillDeleting(stillDeleting)
		var requeue *ackrequeue.RequeueNeededAfter
		if !errors.As(got, &requeue) {
			t.Fatalf("expected RequeueNeededAfter, got %T", got)
		}
		if requeue.Duration() != ackrequeue.DefaultRequeueAfterDuration {
			t.Errorf("duration = %v, want %v", requeue.Duration(), ackrequeue.DefaultRequeueAfterDuration)
		}
		var apiErr smithy.APIError
		if errors.As(got, &apiErr) {
			t.Errorf("requeue error must not unwrap to an API error, or it is classified terminal")
		}
	})
	for name, in := range map[string]error{"other invalid parameter": otherInvalid, "non-API error": plain, "nil": nil} {
		t.Run(name+" passes through", func(t *testing.T) {
			if got := requeueOnSecretStillDeleting(in); got != in {
				t.Errorf("got %v, want %v", got, in)
			}
		})
	}
}

func TestValidateRefreshTokenRotation(t *testing.T) {
	tests := []struct {
		name    string
		rtr     *svcapitypes.RefreshTokenRotationType
		wantErr bool
	}{
		{"unset", nil, false},
		{"feature set", &svcapitypes.RefreshTokenRotationType{Feature: aws.String("ENABLED")}, false},
		{"feature missing", &svcapitypes.RefreshTokenRotationType{RetryGracePeriodSeconds: aws.Int64(30)}, true},
		{"feature empty", &svcapitypes.RefreshTokenRotationType{Feature: aws.String("")}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRefreshTokenRotation(tt.rtr)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateRefreshTokenRotation() err = %v, wantErr %v", err, tt.wantErr)
			}
			var terminal *ackerr.TerminalError
			if tt.wantErr && !errors.As(err, &terminal) {
				t.Errorf("expected a terminal error, got %T", err)
			}
		})
	}
}
