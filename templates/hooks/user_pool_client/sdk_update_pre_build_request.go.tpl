	if delta.DifferentAt("Spec.ClientSecret") {
		if err = rm.addClientSecret(ctx, desired); err != nil {
			return nil, err
		}
		if !delta.DifferentExcept("Spec.ClientSecret") {
			ko := desired.ko.DeepCopy()
			rm.setStatusDefaults(ko)
			return &resource{ko}, nil
		}
	}
