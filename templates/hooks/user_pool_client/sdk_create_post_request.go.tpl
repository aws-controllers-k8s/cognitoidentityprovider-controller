	if err != nil && exportedSecret != "" {
		rm.rollbackClientSecretExport(ctx, desired, err)
	}
