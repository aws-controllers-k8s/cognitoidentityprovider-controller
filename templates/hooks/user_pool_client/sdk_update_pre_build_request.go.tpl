	if delta.DifferentAt("Spec.ClientSecret") {
		// Return right after adding the secret so its status is persisted even
		// if applying the other changes would fail; those are applied on the
		// next reconcile.
		if err = rm.addClientSecret(ctx, desired); err != nil {
			return nil, err
		}
		ko := desired.ko.DeepCopy()
		rm.setStatusDefaults(ko)
		return &resource{ko}, nil
	}
