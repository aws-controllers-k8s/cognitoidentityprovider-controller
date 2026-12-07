	if exportedSecret != "" {
		if err = rm.setClientSecretStatusFromList(ctx, ko); err != nil {
			return nil, err
		}
	}
