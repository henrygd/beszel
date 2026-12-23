// Package users handles user-related custom functionality.
package users

import (
	"errors"
	"log"
	"net/http"

	"github.com/henrygd/beszel/internal/hub/utils"
	"github.com/henrygd/beszel/internal/migrations"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

type UserManager struct {
	app core.App
}

var errBootstrapUnavailable = errors.New("bootstrap unavailable")

func NewUserManager(app core.App) *UserManager {
	return &UserManager{
		app: app,
	}
}

// oauthDefaultRole returns the role for new OAuth users from OAUTH_DEFAULT_USER_ROLE.
// Only "user" and "readonly" are accepted; anything else (including "admin") falls back to "user".
func oauthDefaultRole(app core.App) string {
	role, _ := utils.GetEnv("OAUTH_DEFAULT_USER_ROLE")
	switch role {
	case "readonly":
		return role
	case "", "user":
	default:
		app.Logger().Warn("Invalid OAUTH_DEFAULT_USER_ROLE, using \"user\"", "value", role)
	}
	return "user"
}

// InitializeOAuthUserRole prevents self-registration from assigning a privileged role.
func (um *UserManager) InitializeOAuthUserRole(e *core.RecordAuthWithOAuth2RequestEvent) error {
	if e.IsNewRecord {
		if e.CreateData == nil {
			e.CreateData = make(map[string]any)
		}
		// Drop role modifiers so the default is always used.
		for _, key := range []string{"+role", "role+", "role-"} {
			delete(e.CreateData, key)
		}
		e.CreateData["role"] = oauthDefaultRole(e.App)
	}
	return e.Next()
}

// Initialize user role if not set
func (um *UserManager) InitializeUserRole(e *core.RecordEvent) error {
	if e.Record.GetString("role") == "" {
		e.Record.Set("role", "user")
	}
	return e.Next()
}

// Initialize user settings with defaults if not set
func (um *UserManager) InitializeUserSettings(e *core.RecordEvent) error {
	record := e.Record
	// initialize settings with defaults (zero values can be ignored)
	settings := struct {
		ChartTime      string   `json:"chartTime"`
		MaxChartPeriod string   `json:"maxChartPeriod"`
		Emails         []string `json:"emails"`
	}{
		ChartTime:      "1h",
		MaxChartPeriod: "30d",
	}
	record.UnmarshalJSONField("settings", &settings)
	// get user email from auth record
	var user struct {
		Email string `db:"email"`
	}
	err := e.App.DB().NewQuery("SELECT email FROM users WHERE id = {:id}").Bind(dbx.Params{
		"id": record.GetString("user"),
	}).One(&user)
	if err != nil {
		log.Println("failed to get user email", "err", err)
		return err
	}
	settings.Emails = []string{user.Email}
	record.Set("settings", settings)
	return e.Next()
}

// Custom API endpoint to create the first user.
// Mimics previous default behavior in PocketBase < 0.23.0 allowing user to be created through the Beszel UI.
func (um *UserManager) CreateFirstUser(e *core.RequestEvent) error {
	// Consume the complete body before evaluating the one-time bootstrap state.
	data := struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}{}
	if err := e.BindBody(&data); err != nil {
		return e.JSON(http.StatusBadRequest, map[string]string{"err": err.Error()})
	}
	if data.Email == "" || data.Password == "" {
		return e.JSON(http.StatusBadRequest, map[string]string{"err": "Bad request"})
	}
	// bcrypt (used by the password field) rejects passwords longer than 72
	// bytes; PocketBase's field validation counts characters, so a multibyte
	// password can pass it and then fail hashing with a confusing error.
	if len(data.Password) > 72 {
		return e.JSON(http.StatusBadRequest, map[string]string{"err": "Password must be less than 72 bytes."})
	}

	err := um.app.RunInTransaction(func(txApp core.App) error {
		totalUsers, err := txApp.CountRecords("users")
		if err != nil {
			return err
		}
		if totalUsers > 0 {
			return errBootstrapUnavailable
		}

		adminUsers, err := txApp.FindAllRecords(core.CollectionNameSuperusers)
		if err != nil {
			return err
		}
		if len(adminUsers) != 1 || adminUsers[0].GetString("email") != migrations.TempAdminEmail {
			return errBootstrapUnavailable
		}

		collection, err := txApp.FindCollectionByNameOrId("users")
		if err != nil {
			return err
		}
		user := core.NewRecord(collection)
		user.SetEmail(data.Email)
		user.SetPassword(data.Password)
		user.Set("role", "admin")
		user.Set("verified", true)
		if err := txApp.Save(user); err != nil {
			return err
		}

		collection, err = txApp.FindCollectionByNameOrId(core.CollectionNameSuperusers)
		if err != nil {
			return err
		}
		adminUser := core.NewRecord(collection)
		adminUser.SetEmail(data.Email)
		adminUser.SetPassword(data.Password)
		if err := txApp.Save(adminUser); err != nil {
			return err
		}

		return txApp.Delete(adminUsers[0])
	})
	if errors.Is(err, errBootstrapUnavailable) {
		return e.JSON(http.StatusForbidden, map[string]string{"err": "Forbidden"})
	}
	if err != nil {
		return e.JSON(http.StatusInternalServerError, map[string]string{"err": err.Error()})
	}

	return e.JSON(http.StatusOK, map[string]string{"msg": "User created"})
}
