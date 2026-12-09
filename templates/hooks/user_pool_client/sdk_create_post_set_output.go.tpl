	if exportedSecret != "" {
		// Recorded before the lookup so that a failed lookup can be recovered
		// on the next reconcile without re-exporting.
		target := clientSecretTarget(desired)
		ko.Status.ClientSecretExportedTo = &target
		if err = rm.setClientSecretStatusFromList(ctx, ko); err != nil {
			return &resource{ko}, err
		}
	}
