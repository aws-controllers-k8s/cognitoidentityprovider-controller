	if ko.Spec.PublishSecretsInAWSSecretsManager != nil {
		ko.Spec.PublishSecretsInAWSSecretsManager = aws.Bool(ko.Status.ClientSecretARN != nil)
	}
