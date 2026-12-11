	if err = validateRefreshTokenRotation(desired.ko.Spec.RefreshTokenRotation); err != nil {
		return nil, err
	}
