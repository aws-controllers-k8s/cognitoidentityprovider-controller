	if a.ko.Spec.ClientSecret != nil && a.ko.Status.ClientSecretID == nil && b.ko.Status.ClientSecretID == nil {
		delta.Add("Spec.ClientSecret", a.ko.Spec.ClientSecret, b.ko.Spec.ClientSecret)
	}
