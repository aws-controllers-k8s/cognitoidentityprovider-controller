package user_pool_client

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	ackv1alpha1 "github.com/aws-controllers-k8s/runtime/apis/core/v1alpha1"
	ackerr "github.com/aws-controllers-k8s/runtime/pkg/errors"
	ackrequeue "github.com/aws-controllers-k8s/runtime/pkg/requeue"
	ackrtlog "github.com/aws-controllers-k8s/runtime/pkg/runtime/log"
	svcsdk "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	svcsdktypes "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"github.com/aws/smithy-go"

	svcapitypes "github.com/aws-controllers-k8s/cognitoidentityprovider-controller/apis/v1alpha1"
)

const (
	clientSecretModeExport = "Export"

	// maxActiveClientSecrets is the number of active secrets Cognito allows
	// on a single app client.
	maxActiveClientSecrets = 2

	// generatedClientSecretBytes yields a 48 character URL-safe secret, within
	// Cognito's 24-64 character bounds for custom client secrets.
	generatedClientSecretBytes = 36

	// clientSecretRetryDelay is how long to wait before retrying conditions the
	// user can fix outside the CR.
	clientSecretRetryDelay = 30 * time.Second

	clientSecretListAttempts = 3
	clientSecretListDelay    = 2 * time.Second
)

// prepareClientSecretExport validates spec.clientSecret and, when an export is
// requested, generates a secret value and writes it to the destination
// Kubernetes Secret BEFORE it is sent to Cognito, so a failed AWS call never
// loses a value. It returns an empty string when no export is requested.
func (rm *resourceManager) prepareClientSecretExport(
	ctx context.Context,
	r *resource,
) (string, error) {
	cfg := r.ko.Spec.ClientSecret
	if cfg == nil {
		return "", nil
	}
	if r.ko.Spec.ClientSecretMode == nil || *r.ko.Spec.ClientSecretMode != clientSecretModeExport {
		return "", ackerr.NewTerminalError(
			fmt.Errorf("spec.clientSecretMode must be %q", clientSecretModeExport),
		)
	}
	if cfg.Name == "" || cfg.Key == "" {
		return "", ackerr.NewTerminalError(
			errors.New("spec.clientSecret.name and spec.clientSecret.key are required"),
		)
	}
	if r.ko.Status.ID == nil && r.ko.Spec.GenerateSecret != nil && *r.ko.Spec.GenerateSecret {
		return "", ackerr.NewTerminalError(
			errors.New("spec.clientSecret and spec.generateSecret cannot both be set on a new client"),
		)
	}

	ref := clientSecretReference(r)
	current, err := rm.rr.SecretValueFromReference(ctx, ref)
	switch {
	case err == nil:
		if current != "" {
			return "", ackerr.NewTerminalError(fmt.Errorf(
				"key %q of Secret %q is not empty; refusing to overwrite it",
				ref.Key, ref.Name,
			))
		}
	case errors.Is(err, ackerr.SecretNotFound):
		// Either the Secret or only the key is missing. WriteToSecret below
		// tells them apart, since it requires the Secret to exist.
	case errors.Is(err, ackerr.SecretTypeNotSupported):
		return "", ackerr.NewTerminalError(err)
	default:
		return "", err
	}

	value, err := generateClientSecret()
	if err != nil {
		return "", err
	}
	if err := rm.rr.WriteToSecret(ctx, value, ref.Namespace, ref.Name, ref.Key); err != nil {
		if errors.Is(err, ackerr.SecretNotFound) {
			return "", ackrequeue.NeededAfter(fmt.Errorf(
				"destination Secret %s/%s must exist before the client secret can be exported",
				ref.Namespace, ref.Name,
			), clientSecretRetryDelay)
		}
		return "", err
	}
	return value, nil
}

// rollbackClientSecretExport clears the value written by
// prepareClientSecretExport once Cognito has definitively rejected the
// request, so a retry is not blocked by the non-empty key guard. Errors that
// carry no API response (e.g. timeouts) are left alone because Cognito may
// have created the secret.
func (rm *resourceManager) rollbackClientSecretExport(
	ctx context.Context,
	r *resource,
	cause error,
) {
	var apiErr smithy.APIError
	if !errors.As(cause, &apiErr) {
		return
	}
	rlog := ackrtlog.FromContext(ctx)
	ref := clientSecretReference(r)
	if err := rm.rr.WriteToSecret(ctx, "", ref.Namespace, ref.Name, ref.Key); err != nil {
		rlog.Info("failed to clear exported client secret after AWS error", "error", err)
	}
}

// addClientSecret adds a secret to an existing client, exporting its value to
// the destination Secret, and records the Cognito secret ID and creation date
// in desired's status.
func (rm *resourceManager) addClientSecret(
	ctx context.Context,
	desired *resource,
) (err error) {
	rlog := ackrtlog.FromContext(ctx)
	exit := rlog.Trace("rm.addClientSecret")
	defer func() { exit(err) }()

	if desired.ko.Spec.ClientSecret == nil {
		return nil
	}
	secrets, err := rm.listClientSecrets(ctx, desired.ko)
	if err != nil {
		return err
	}
	if recovered, err := recoverClientSecretStatus(desired, secrets); recovered || err != nil {
		return err
	}
	if len(secrets) >= maxActiveClientSecrets {
		return ackrequeue.NeededAfter(fmt.Errorf(
			"client already has %d active secrets; delete one outside ACK before exporting a new one",
			len(secrets),
		), clientSecretRetryDelay)
	}

	value, err := rm.prepareClientSecretExport(ctx, desired)
	if err != nil {
		return err
	}
	resp, err := rm.sdkapi.AddUserPoolClientSecret(ctx, &svcsdk.AddUserPoolClientSecretInput{
		UserPoolId:   desired.ko.Spec.UserPoolID,
		ClientId:     desired.ko.Status.ID,
		ClientSecret: &value,
	})
	rm.metrics.RecordAPICall("UPDATE", "AddUserPoolClientSecret", err)
	if err != nil {
		rm.rollbackClientSecretExport(ctx, desired, err)
		return err
	}
	setClientSecretStatus(desired, resp.ClientSecretDescriptor)
	return nil
}

// recoverClientSecretStatus handles a client whose secret was created and
// exported by this controller but whose status lookup failed: the export
// target is recorded while the secret ID is not. The secret is recorded
// instead of exporting a new one, which the non-empty key guard would reject.
func recoverClientSecretStatus(
	r *resource,
	secrets []svcsdktypes.ClientSecretDescriptorType,
) (bool, error) {
	exportedTo := r.ko.Status.ClientSecretExportedTo
	if r.ko.Status.ClientSecretID != nil || exportedTo == nil || *exportedTo != clientSecretTarget(r) {
		return false, nil
	}
	if len(secrets) != 1 {
		return true, ackerr.NewTerminalError(fmt.Errorf(
			"secret was exported to %s but %d client secrets exist, cannot tell which one it is",
			*exportedTo, len(secrets),
		))
	}
	setClientSecretStatus(r, &secrets[0])
	return true, nil
}

// setClientSecretStatusFromList records the status of the only secret on a
// client that was just created with spec.clientSecret.
func (rm *resourceManager) setClientSecretStatusFromList(
	ctx context.Context,
	ko *svcapitypes.UserPoolClient,
) error {
	var secrets []svcsdktypes.ClientSecretDescriptorType
	var err error
	for attempt := 0; attempt < clientSecretListAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(clientSecretListDelay):
			}
		}
		secrets, err = rm.listClientSecrets(ctx, ko)
		if err == nil && len(secrets) == 1 {
			setClientSecretStatus(&resource{ko}, &secrets[0])
			return nil
		}
	}
	if err == nil {
		err = fmt.Errorf("expected exactly one client secret after creation, found %d", len(secrets))
	}
	return err
}

func (rm *resourceManager) listClientSecrets(
	ctx context.Context,
	ko *svcapitypes.UserPoolClient,
) ([]svcsdktypes.ClientSecretDescriptorType, error) {
	var secrets []svcsdktypes.ClientSecretDescriptorType
	input := &svcsdk.ListUserPoolClientSecretsInput{
		UserPoolId: ko.Spec.UserPoolID,
		ClientId:   ko.Status.ID,
	}
	for {
		resp, err := rm.sdkapi.ListUserPoolClientSecrets(ctx, input)
		rm.metrics.RecordAPICall("READ_MANY", "ListUserPoolClientSecrets", err)
		if err != nil {
			return nil, err
		}
		secrets = append(secrets, resp.ClientSecrets...)
		if resp.NextToken == nil {
			return secrets, nil
		}
		input.NextToken = resp.NextToken
	}
}

// clientSecretTarget identifies the destination of spec.clientSecret.
func clientSecretTarget(r *resource) string {
	ref := clientSecretReference(r)
	return ref.Namespace + "/" + ref.Name + "/" + ref.Key
}

func setClientSecretStatus(r *resource, d *svcsdktypes.ClientSecretDescriptorType) {
	if d == nil {
		return
	}
	target := clientSecretTarget(r)
	r.ko.Status.ClientSecretExportedTo = &target
	r.ko.Status.ClientSecretID = d.ClientSecretId
	r.ko.Status.ClientSecretCreateDate = nil
	if d.ClientSecretCreateDate != nil {
		date := d.ClientSecretCreateDate.UTC().Format(time.RFC3339)
		r.ko.Status.ClientSecretCreateDate = &date
	}
}

// clientSecretReference returns spec.clientSecret with the namespace
// defaulted to the resource's own.
func clientSecretReference(r *resource) *ackv1alpha1.SecretKeyReference {
	ref := r.ko.Spec.ClientSecret.DeepCopy()
	if ref.Namespace == "" {
		ref.Namespace = r.ko.Namespace
	}
	return ref
}

func generateClientSecret() (string, error) {
	b := make([]byte, generatedClientSecretBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
