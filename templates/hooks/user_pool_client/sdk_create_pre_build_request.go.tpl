	exportedSecret, err := rm.prepareClientSecretExport(ctx, desired)
	if err != nil {
		return nil, err
	}
