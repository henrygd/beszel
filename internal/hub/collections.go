package hub

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/hub/utils"
)

type collectionRules struct {
	list   *string
	view   *string
	create *string
	update *string
	delete *string
}

// setCollectionAuthSettings applies Beszel's collection auth settings.
func setCollectionAuthSettings(app core.App) error {
	usersCollection, err := app.FindCollectionByNameOrId("users")
	if err != nil {
		return err
	}
	superusersCollection, err := app.FindCollectionByNameOrId(core.CollectionNameSuperusers)
	if err != nil {
		return err
	}

	// disable email auth if DISABLE_PASSWORD_AUTH env var is set
	disablePasswordAuth, _ := utils.GetEnv("DISABLE_PASSWORD_AUTH")
	usersCollection.PasswordAuth.Enabled = disablePasswordAuth != "true"
	usersCollection.PasswordAuth.IdentityFields = []string{"email"}
	// allow oauth user creation if USER_CREATION is set
	if userCreation, _ := utils.GetEnv("USER_CREATION"); userCreation == "true" {
		cr := "@request.context = 'oauth2'"
		usersCollection.CreateRule = &cr
	} else {
		usersCollection.CreateRule = nil
	}

	// enable mfaOtp mfa if MFA_OTP env var is set
	mfaOtp, _ := utils.GetEnv("MFA_OTP")
	usersCollection.OTP.Length = 6
	superusersCollection.OTP.Length = 6
	usersCollection.OTP.Enabled = mfaOtp == "true"
	usersCollection.MFA.Enabled = mfaOtp == "true"
	superusersCollection.OTP.Enabled = mfaOtp == "true" || mfaOtp == "superusers"
	superusersCollection.MFA.Enabled = mfaOtp == "true" || mfaOtp == "superusers"
	if err := app.Save(superusersCollection); err != nil {
		return err
	}
	if err := app.Save(usersCollection); err != nil {
		return err
	}

	// When SHARE_ALL_SYSTEMS is enabled, any authenticated user can read
	// system-scoped data. Write rules continue to block readonly users.
	shareAllSystems, _ := utils.GetEnv("SHARE_ALL_SYSTEMS")

	authenticatedRule := "@request.auth.id != \"\""
	systemsMemberRule := authenticatedRule + " && users.id ?= @request.auth.id"
	systemMemberRule := authenticatedRule + " && system.users.id ?= @request.auth.id"

	systemsReadRule := systemsMemberRule
	systemScopedReadRule := systemMemberRule
	if shareAllSystems == "true" {
		systemsReadRule = authenticatedRule
		systemScopedReadRule = authenticatedRule
	}
	systemsWriteRule := systemsReadRule + " && @request.auth.role != \"readonly\""
	systemScopedWriteRule := systemScopedReadRule + " && @request.auth.role != \"readonly\""

	// Only admins can change which users a system is shared with.
	systemsUpdateRule := systemsWriteRule + ` && (@request.body.users:changed = false || @request.auth.role = "admin")`
	// Only admins can create a system shared with other users. Non-admins
	// can create a system for themselves only, matching the update rule.
	systemsCreateRule := systemsWriteRule + ` && (@request.auth.role = "admin" || (users.id ?= @request.auth.id && @request.body.users:length = 1))`

	if err := applyCollectionRules(app, []string{"systems"}, collectionRules{
		list:   &systemsReadRule,
		view:   &systemsReadRule,
		create: &systemsCreateRule,
		update: &systemsUpdateRule,
		delete: &systemsWriteRule,
	}); err != nil {
		return err
	}

	if err := applyCollectionRules(app, []string{"containers", "container_stats", "system_stats", "systemd_services", "network_monitor_stats", "pve_stats", "pve_guests"}, collectionRules{
		list: &systemScopedReadRule,
	}); err != nil {
		return err
	}

	if err := applyCollectionRules(app, []string{"smart_devices"}, collectionRules{
		list:   &systemScopedReadRule,
		view:   &systemScopedReadRule,
		delete: &systemScopedWriteRule,
	}); err != nil {
		return err
	}
	if err := applyCollectionRules(app, []string{"zfs_pools"}, collectionRules{
		list: &systemScopedReadRule,
		view: &systemScopedReadRule,
	}); err != nil {
		return err
	}

	// The system of an existing fingerprint cannot be changed through the API.
	fingerprintsUpdateRule := systemScopedWriteRule + " && @request.body.system:changed = false"
	if err := applyCollectionRules(app, []string{"fingerprints"}, collectionRules{
		list:   &systemScopedWriteRule,
		view:   &systemScopedWriteRule,
		create: &systemScopedWriteRule,
		update: &fingerprintsUpdateRule,
		delete: &systemScopedWriteRule,
	}); err != nil {
		return err
	}

	if err := applyCollectionRules(app, []string{"network_monitors"}, collectionRules{
		list:   &systemScopedReadRule,
		view:   &systemScopedReadRule,
		create: &systemScopedWriteRule,
		update: &systemScopedWriteRule,
		delete: &systemScopedWriteRule,
	}); err != nil {
		return err
	}

	// Alerts belong to their user and may only reference systems the user can access.
	// The user and system of an existing alert cannot be changed through the API.
	// Readonly users can still manage their own alerts, so these build on the read rule.
	alertsOwnerRule := authenticatedRule + " && user = @request.auth.id"
	alertsCreateRule := alertsOwnerRule
	alertsUpdateRule := alertsOwnerRule + " && @request.body.user:changed = false && @request.body.system:changed = false"
	if shareAllSystems != "true" {
		alertsCreateRule += " && system.users.id ?= @request.auth.id"
		alertsUpdateRule += " && system.users.id ?= @request.auth.id"
	}
	if err := applyCollectionRules(app, []string{"alerts"}, collectionRules{
		list:   &alertsOwnerRule,
		create: &alertsCreateRule,
		update: &alertsUpdateRule,
		delete: &alertsOwnerRule,
	}); err != nil {
		return err
	}

	// Notes are private to their user and follow the same rules as alerts.
	if err := applyCollectionRules(app, []string{"system_notes"}, collectionRules{
		list:   &alertsOwnerRule,
		view:   &alertsOwnerRule,
		create: &alertsCreateRule,
		update: &alertsUpdateRule,
		delete: &alertsOwnerRule,
	}); err != nil {
		return err
	}

	if err := applyCollectionRules(app, []string{"system_details"}, collectionRules{
		list: &systemScopedReadRule,
		view: &systemScopedReadRule,
	}); err != nil {
		return err
	}

	// User settings and quiet hours belong to their user, and the user of an
	// existing record cannot be changed through the API.
	userOwnedRule := authenticatedRule + " && user = @request.auth.id"
	userOwnedUpdateRule := userOwnedRule + " && @request.body.user:changed = false"
	if err := applyCollectionRules(app, []string{"user_settings"}, collectionRules{
		list:   &userOwnedRule,
		create: &userOwnedRule,
		update: &userOwnedUpdateRule,
	}); err != nil {
		return err
	}
	if err := applyCollectionRules(app, []string{"quiet_hours"}, collectionRules{
		list:   &userOwnedRule,
		view:   &userOwnedRule,
		create: &userOwnedRule,
		update: &userOwnedUpdateRule,
		delete: &userOwnedRule,
	}); err != nil {
		return err
	}

	return nil
}

func applyCollectionRules(app core.App, collectionNames []string, rules collectionRules) error {
	for _, collectionName := range collectionNames {
		collection, err := app.FindCollectionByNameOrId(collectionName)
		if err != nil {
			return err
		}
		collection.ListRule = rules.list
		collection.ViewRule = rules.view
		collection.CreateRule = rules.create
		collection.UpdateRule = rules.update
		collection.DeleteRule = rules.delete
		if err := app.Save(collection); err != nil {
			return err
		}
	}
	return nil
}
