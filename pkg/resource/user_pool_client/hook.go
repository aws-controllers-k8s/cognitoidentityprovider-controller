package user_pool_client

import (
	"errors"
	"strings"

	ackerr "github.com/aws-controllers-k8s/runtime/pkg/errors"
	ackrequeue "github.com/aws-controllers-k8s/runtime/pkg/requeue"
	smithy "github.com/aws/smithy-go"

	svcapitypes "github.com/aws-controllers-k8s/cognitoidentityprovider-controller/apis/v1alpha1"
)

func requeueOnSecretStillDeleting(err error) error {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) &&
		apiErr.ErrorCode() == "InvalidParameterException" &&
		strings.Contains(apiErr.ErrorMessage(), "secret is still being deleted") {
		return ackrequeue.NeededAfter(errors.New(apiErr.ErrorMessage()), ackrequeue.DefaultRequeueAfterDuration)
	}
	return err
}

func validateRefreshTokenRotation(rtr *svcapitypes.RefreshTokenRotationType) error {
	if rtr != nil && (rtr.Feature == nil || *rtr.Feature == "") {
		return ackerr.NewTerminalError(errors.New("refreshTokenRotation.feature is required when refreshTokenRotation is set"))
	}
	return nil
}
