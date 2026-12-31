package model

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	AuthIdentityProviderPhone         = "phone"
	AuthIdentityProviderEmail         = "email"
	AuthIdentityProviderWeChatUnionID = "wechat_unionid"
	AuthIdentityProviderGoogle        = "google"
	AuthIdentityProviderApple         = "apple"
)

var (
	ErrAuthIdentityInvalid      = errors.New("auth identity is invalid")
	ErrAuthIdentityAlreadyBound = errors.New("auth identity is already bound")
	ErrAuthIdentityDeleted      = errors.New("auth identity owner has been deleted")
	ErrAuthIdentityRegDisabled  = errors.New("new user registration is disabled")
	ErrPhoneInvalid             = errors.New("invalid phone number")

	errAuthIdentitySignupRace = errors.New("auth identity signup race")

	cnMobilePattern = regexp.MustCompile(`^1[3-9]\d{9}$`)
	e164Pattern     = regexp.MustCompile(`^\+[1-9]\d{6,14}$`)
)

// UserAuthIdentity maps verified external/mobile identities (E.164 phone,
// WeChat Open Platform unionid, Apple subject) to a single User account.
// It is intentionally separate from legacy User.WeChatId (MP openid).
type UserAuthIdentity struct {
	Id         int    `json:"id" gorm:"primaryKey"`
	UserId     int    `json:"user_id" gorm:"not null;uniqueIndex:ux_user_auth_identity_user_provider,priority:1"`
	Provider   string `json:"provider" gorm:"type:varchar(32);not null;uniqueIndex:ux_user_auth_identity_user_provider,priority:2;uniqueIndex:ux_user_auth_identity_provider_subject,priority:1"`
	Subject    string `json:"subject" gorm:"type:varchar(128);not null;uniqueIndex:ux_user_auth_identity_provider_subject,priority:2"`
	Meta       string `json:"-" gorm:"type:text"`
	VerifiedAt int64  `json:"verified_at" gorm:"not null;default:0"`
	CreatedAt  int64  `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt  int64  `json:"updated_at" gorm:"autoUpdateTime"`
}

func (UserAuthIdentity) TableName() string {
	return "user_auth_identities"
}

// NormalizePhoneE164 normalizes mainland China 11-digit mobiles and E.164 numbers.
func NormalizePhoneE164(raw string) (string, error) {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		switch r {
		case ' ', '-', '(', ')', '\t':
			continue
		default:
			b.WriteRune(r)
		}
	}
	cleaned := b.String()
	if cleaned == "" {
		return "", ErrPhoneInvalid
	}
	if rest, ok := strings.CutPrefix(cleaned, "0086"); ok && cnMobilePattern.MatchString(rest) {
		return "+86" + rest, nil
	}
	if cnMobilePattern.MatchString(cleaned) {
		return "+86" + cleaned, nil
	}
	if rest, ok := strings.CutPrefix(cleaned, "86"); ok && cnMobilePattern.MatchString(rest) {
		return "+86" + rest, nil
	}
	if !e164Pattern.MatchString(cleaned) {
		return "", ErrPhoneInvalid
	}
	return cleaned, nil
}

// MaskPhoneE164 masks the middle digits of an E.164 phone number for UI display.
func MaskPhoneE164(e164 string) string {
	if rest, ok := strings.CutPrefix(e164, "+86"); ok && len(rest) == 11 {
		return "+86" + rest[:3] + "****" + rest[7:]
	}
	if len(e164) <= 6 {
		return "****"
	}
	return e164[:3] + "****" + e164[len(e164)-4:]
}

// MaskPhoneDisplayName formats a phone number for default user display_name
// without the "+86" prefix on mainland China 11-digit mobiles.
func MaskPhoneDisplayName(e164 string) string {
	if rest, ok := strings.CutPrefix(e164, "+86"); ok && len(rest) == 11 {
		return rest[:3] + "****" + rest[7:]
	}
	return truncateRunes(MaskPhoneE164(e164), UserNameMaxLength)
}

func GetUserByAuthIdentity(provider, subject string) (*User, error) {
	provider = strings.TrimSpace(provider)
	subject = strings.TrimSpace(subject)
	if provider == "" || subject == "" {
		return nil, ErrAuthIdentityInvalid
	}
	var identity UserAuthIdentity
	if err := DB.Where("provider = ? AND subject = ?", provider, subject).First(&identity).Error; err != nil {
		return nil, err
	}
	var user User
	if err := DB.Omit("password", "access_token").First(&user, identity.UserId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAuthIdentityDeleted
		}
		return nil, err
	}
	return &user, nil
}

func GetUserAuthIdentitiesByUserId(userId int) ([]UserAuthIdentity, error) {
	if userId <= 0 {
		return nil, ErrAuthIdentityInvalid
	}
	var rows []UserAuthIdentity
	err := DB.Where("user_id = ?", userId).Find(&rows).Error
	return rows, err
}

// MaskEmailDisplay masks an email for UI display while returning "" for empty
// or malformed inputs (unlike common.MaskEmail, which emits "***masked***").
func MaskEmailDisplay(raw string) string {
	normalized := NormalizeEmail(raw)
	if normalized == "" {
		return ""
	}
	local, domain, ok := strings.Cut(normalized, "@")
	if !ok || local == "" || domain == "" {
		return ""
	}
	runes := []rune(local)
	visible := string(runes[:1])
	if len(runes) > 2 {
		visible = string(runes[:2])
	}
	return visible + "***@" + domain
}

// MaskEmailDisplayName formats a masked email for default user display_name
// capped at UserNameMaxLength runes to match the users.display_name validator.
func MaskEmailDisplayName(raw string) string {
	masked := MaskEmailDisplay(raw)
	if masked == "" {
		return ""
	}
	return truncateRunes(masked, UserNameMaxLength)
}

type authIdentityMetaPayload struct {
	Source      string `json:"source"`
	EmailMasked string `json:"email_masked,omitempty"`
}

// BuildAppleAuthIdentityMeta encodes non-secret masked email metadata for an
// Apple identity row without touching authoritative users.email.
func BuildAppleAuthIdentityMeta(maskedEmail string) string {
	cleaned := strings.TrimSpace(maskedEmail)
	if cleaned == "" {
		return "apple"
	}
	raw, err := common.Marshal(authIdentityMetaPayload{
		Source:      "apple",
		EmailMasked: cleaned,
	})
	if err != nil {
		return "apple"
	}
	return string(raw)
}

// ExtractAuthIdentityMaskedEmail reads a previously saved masked email from a
// JSON identity metadata payload, returning "" for legacy plain-string meta.
func ExtractAuthIdentityMaskedEmail(meta string) string {
	trimmed := strings.TrimSpace(meta)
	if !strings.HasPrefix(trimmed, "{") {
		return ""
	}
	var payload authIdentityMetaPayload
	if err := common.UnmarshalJsonStr(trimmed, &payload); err != nil {
		return ""
	}
	return strings.TrimSpace(payload.EmailMasked)
}

// UpdateUserAuthIdentityMeta updates the metadata column for an existing identity row.
func UpdateUserAuthIdentityMeta(userId int, provider, subject, meta string) error {
	if DB == nil || userId <= 0 || strings.TrimSpace(provider) == "" || strings.TrimSpace(subject) == "" {
		return ErrAuthIdentityInvalid
	}
	return DB.Model(&UserAuthIdentity{}).
		Where("user_id = ? AND provider = ? AND subject = ?", userId, strings.TrimSpace(provider), strings.TrimSpace(subject)).
		Update("meta", meta).Error
}

// PopulateUserMaskedPhones attaches masked phone strings to users in one batch
// query without exposing plaintext E.164 phone numbers.
func PopulateUserMaskedPhones(db *gorm.DB, users []*User) error {
	if db == nil || len(users) == 0 {
		return nil
	}
	seen := make(map[int]struct{}, len(users))
	ids := make([]int, 0, len(users))
	for _, user := range users {
		if user == nil || user.Id <= 0 {
			continue
		}
		if _, ok := seen[user.Id]; ok {
			continue
		}
		seen[user.Id] = struct{}{}
		ids = append(ids, user.Id)
	}
	if len(ids) == 0 {
		return nil
	}
	var rows []UserAuthIdentity
	if err := db.Select("user_id", "subject").
		Where("provider = ? AND user_id IN ?", AuthIdentityProviderPhone, ids).
		Find(&rows).Error; err != nil {
		return err
	}
	maskedByUser := make(map[int]string, len(rows))
	for _, row := range rows {
		maskedByUser[row.UserId] = MaskPhoneE164(row.Subject)
	}
	for _, user := range users {
		if user == nil {
			continue
		}
		user.PhoneMasked = maskedByUser[user.Id]
	}
	return nil
}

// UserAuthIdentitySummary returns non-secret binding status for GetSelf / login DTOs.
func UserAuthIdentitySummary(userId int) (phoneMasked string, appleEmailMasked string, wechatOpenBound bool, googleBound bool, appleBound bool) {
	if userId <= 0 || DB == nil {
		return "", "", false, false, false
	}
	rows, err := GetUserAuthIdentitiesByUserId(userId)
	if err != nil {
		return "", "", false, false, false
	}
	for _, row := range rows {
		switch row.Provider {
		case AuthIdentityProviderPhone:
			phoneMasked = MaskPhoneE164(row.Subject)
		case AuthIdentityProviderWeChatUnionID:
			wechatOpenBound = true
		case AuthIdentityProviderGoogle:
			googleBound = true
		case AuthIdentityProviderApple:
			appleBound = true
			if extracted := ExtractAuthIdentityMaskedEmail(row.Meta); extracted != "" {
				appleEmailMasked = extracted
			}
		}
	}
	return phoneMasked, appleEmailMasked, wechatOpenBound, googleBound, appleBound
}

// BindUserAuthIdentityWithTx atomically binds one verified provider subject to userId.
// Repeating the identical (userId, provider, subject) mapping is idempotent.
func BindUserAuthIdentityWithTx(tx *gorm.DB, userId int, provider, subject, meta string) error {
	provider = strings.TrimSpace(provider)
	subject = strings.TrimSpace(subject)
	if tx == nil || userId <= 0 || provider == "" || subject == "" {
		return ErrAuthIdentityInvalid
	}
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		if err := tx.Model(&User{}).Where("id = ?", userId).UpdateColumn("id", gorm.Expr("id")).Error; err != nil {
			return err
		}
	}
	var user User
	if err := lockForUpdate(tx).Select("id", "status").First(&user, userId).Error; err != nil {
		return err
	}
	if user.Status != common.UserStatusEnabled {
		return ErrUserSessionInactive
	}
	now := time.Now().Unix()
	record := UserAuthIdentity{
		UserId:     userId,
		Provider:   provider,
		Subject:    subject,
		Meta:       meta,
		VerifiedAt: now,
	}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&record).Error; err != nil {
		return err
	}
	var subjectOwner UserAuthIdentity
	if err := tx.Where("provider = ? AND subject = ?", provider, subject).First(&subjectOwner).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrAuthIdentityAlreadyBound
		}
		return err
	}
	if subjectOwner.UserId != userId {
		return ErrAuthIdentityAlreadyBound
	}
	var userBinding UserAuthIdentity
	if err := tx.Where("user_id = ? AND provider = ?", userId, provider).First(&userBinding).Error; err != nil {
		return err
	}
	if userBinding.Subject != subject {
		return ErrAuthIdentityAlreadyBound
	}
	return nil
}

func DeleteUserAuthIdentitiesByUserIdWithTx(tx *gorm.DB, userId int) error {
	if tx == nil || userId <= 0 {
		return nil
	}
	return tx.Where("user_id = ?", userId).Delete(&UserAuthIdentity{}).Error
}

func generateAuthUsername(prefix string) (string, error) {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	name := prefix + hex.EncodeToString(buf[:])
	if len(name) > UserNameMaxLength {
		name = name[:UserNameMaxLength]
	}
	return name, nil
}

// FindOrCreateUserByAuthIdentity resolves an existing identity owner or creates
// a new account and binds the identity atomically, retrying cleanly on signup races.
func FindOrCreateUserByAuthIdentity(provider, subject, usernamePrefix, defaultDisplayName, meta string, onSignup func(int)) (*User, bool, error) {
	provider = strings.TrimSpace(provider)
	subject = strings.TrimSpace(subject)
	if provider == "" || subject == "" {
		return nil, false, ErrAuthIdentityInvalid
	}

	user, err := GetUserByAuthIdentity(provider, subject)
	if err == nil {
		return user, false, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, err
	}
	if !common.RegisterEnabled {
		return nil, false, ErrAuthIdentityRegDisabled
	}

	var created *User
	for range 3 {
		username, genErr := generateAuthUsername(usernamePrefix)
		if genErr != nil {
			return nil, false, genErr
		}
		candidate := &User{
			Username:    username,
			DisplayName: defaultDisplayName,
			Role:        common.RoleCommonUser,
			Status:      common.UserStatusEnabled,
		}
		txErr := DB.Transaction(func(tx *gorm.DB) error {
			if err := candidate.InsertWithTx(tx, 0); err != nil {
				return err
			}
			now := time.Now().Unix()
			record := UserAuthIdentity{
				UserId:     candidate.Id,
				Provider:   provider,
				Subject:    subject,
				Meta:       meta,
				VerifiedAt: now,
			}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&record).Error; err != nil {
				return err
			}
			var owner UserAuthIdentity
			if err := tx.Where("provider = ? AND subject = ?", provider, subject).First(&owner).Error; err != nil {
				return errAuthIdentitySignupRace
			}
			if owner.UserId != candidate.Id {
				return errAuthIdentitySignupRace
			}
			if constant.GenerateDefaultToken {
				if _, err := EnsureDefaultGatewayTokenWithTx(tx, candidate.Id, defaultDisplayName+" default token"); err != nil {
					return err
				}
			}
			return nil
		})
		if errors.Is(txErr, errAuthIdentitySignupRace) {
			winner, lookupErr := GetUserByAuthIdentity(provider, subject)
			if lookupErr == nil {
				return winner, false, nil
			}
			continue
		}
		if txErr != nil {
			return nil, false, txErr
		}
		created = candidate
		break
	}
	if created == nil {
		return nil, false, ErrAuthIdentityAlreadyBound
	}
	created.FinalizeOAuthUserCreation(0, onSignup)
	return created, true, nil
}

func getUniqueUserByEmailWithTx(tx *gorm.DB, email string) (*User, error) {
	email = NormalizeEmail(email)
	if email == "" {
		return nil, ErrEmailNotFound
	}
	var candidates []User
	if err := tx.Where("LOWER(email) = ?", email).Find(&candidates).Error; err != nil {
		return nil, err
	}
	var matched *User
	for i := range candidates {
		if NormalizeEmail(candidates[i].Email) != email {
			continue
		}
		if matched != nil {
			return nil, ErrEmailAmbiguous
		}
		matched = &candidates[i]
	}
	if matched == nil {
		return nil, ErrEmailNotFound
	}
	return matched, nil
}

func getUniqueUserByOidcID(oidcID string) (*User, error) {
	oidcID = strings.TrimSpace(oidcID)
	if oidcID == "" {
		return nil, gorm.ErrRecordNotFound
	}
	var candidates []User
	if err := DB.Where("oidc_id = ?", oidcID).Find(&candidates).Error; err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	if len(candidates) > 1 {
		return nil, ErrAuthIdentityAlreadyBound
	}
	return &candidates[0], nil
}

func isOidcIDUsedWithTx(tx *gorm.DB, oidcID string, excludeUserID int) (bool, error) {
	oidcID = strings.TrimSpace(oidcID)
	if oidcID == "" {
		return false, nil
	}
	q := tx.Model(&User{}).Where("oidc_id = ?", oidcID)
	if excludeUserID > 0 {
		q = q.Where("id <> ?", excludeUserID)
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func bindIdentityToExistingUser(user *User, provider, subject, meta string, maybeSetOidcID string) (*User, error) {
	if user.Status != common.UserStatusEnabled {
		return user, nil
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := BindUserAuthIdentityWithTx(tx, user.Id, provider, subject, meta); err != nil {
			return err
		}
		if maybeSetOidcID != "" && user.OidcId == "" {
			used, oidcErr := isOidcIDUsedWithTx(tx, maybeSetOidcID, user.Id)
			if oidcErr != nil {
				return oidcErr
			}
			if !used {
				res := tx.Model(&User{}).Where("id = ? AND (oidc_id = '' OR oidc_id IS NULL)", user.Id).Update("oidc_id", maybeSetOidcID)
				if res.Error != nil {
					return res.Error
				}
				if res.RowsAffected == 1 {
					user.OidcId = maybeSetOidcID
				}
			}
		}
		return nil
	})
	if errors.Is(err, ErrAuthIdentityAlreadyBound) {
		winner, lookupErr := GetUserByAuthIdentity(provider, subject)
		if lookupErr == nil {
			return winner, nil
		}
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	return user, nil
}

// FindOrCreateUserByEmailIdentity resolves a verified email owner from
// user_auth_identities(email) or a unique users.email match, failing closed on
// ambiguous emails, or atomically creates a new account when registration is open.
func FindOrCreateUserByEmailIdentity(email, defaultDisplayName, meta string, onSignup func(int)) (*User, bool, error) {
	email = NormalizeEmail(email)
	if email == "" {
		return nil, false, ErrAuthIdentityInvalid
	}
	displayName := truncateRunes(defaultDisplayName, 20)
	if displayName == "" {
		displayName = "User"
	}

	user, err := GetUserByAuthIdentity(AuthIdentityProviderEmail, email)
	if err == nil {
		// Re-verify authoritative users.email so a stale email identity row left
		// by an earlier change/clear can never grant sign-in access to a former owner.
		if NormalizeEmail(user.Email) == email {
			return user, false, nil
		}
		_ = DB.Where("user_id = ? AND provider = ? AND subject = ?", user.Id, AuthIdentityProviderEmail, email).Delete(&UserAuthIdentity{}).Error
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, err
	}

	existingByEmail, emailErr := GetUniqueUserByEmail(email)
	if emailErr == nil {
		bound, bindErr := bindIdentityToExistingUser(existingByEmail, AuthIdentityProviderEmail, email, meta, "")
		return bound, false, bindErr
	}
	if errors.Is(emailErr, ErrEmailAmbiguous) {
		return nil, false, ErrEmailAmbiguous
	}
	if !errors.Is(emailErr, ErrEmailNotFound) {
		return nil, false, emailErr
	}

	if !common.RegisterEnabled {
		return nil, false, ErrAuthIdentityRegDisabled
	}

	var created *User
	for range 3 {
		username, genErr := generateAuthUsername("eml_")
		if genErr != nil {
			return nil, false, genErr
		}
		candidate := &User{
			Username:    username,
			Email:       email,
			DisplayName: displayName,
			Role:        common.RoleCommonUser,
			Status:      common.UserStatusEnabled,
		}
		var raceUser *User
		txErr := DB.Transaction(func(tx *gorm.DB) error {
			// Acquire the normalized email ownership lock before the first
			// consistent read so MySQL REPEATABLE READ cannot hide concurrent signups.
			if err := lockNormalizedEmail(tx, email); err != nil {
				return err
			}
			existingInTx, txEmailErr := getUniqueUserByEmailWithTx(tx, email)
			if txEmailErr == nil {
				raceUser = existingInTx
				return errAuthIdentitySignupRace
			}
			if errors.Is(txEmailErr, ErrEmailAmbiguous) {
				return ErrEmailAmbiguous
			}
			if !errors.Is(txEmailErr, ErrEmailNotFound) {
				return txEmailErr
			}
			if err := candidate.InsertWithTx(tx, 0); err != nil {
				return err
			}
			now := time.Now().Unix()
			record := UserAuthIdentity{
				UserId:     candidate.Id,
				Provider:   AuthIdentityProviderEmail,
				Subject:    email,
				Meta:       meta,
				VerifiedAt: now,
			}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&record).Error; err != nil {
				return err
			}
			var owner UserAuthIdentity
			if err := tx.Where("provider = ? AND subject = ?", AuthIdentityProviderEmail, email).First(&owner).Error; err != nil {
				return errAuthIdentitySignupRace
			}
			if owner.UserId != candidate.Id {
				return errAuthIdentitySignupRace
			}
			if constant.GenerateDefaultToken {
				if _, err := EnsureDefaultGatewayTokenWithTx(tx, candidate.Id, displayName+" default token"); err != nil {
					return err
				}
			}
			return nil
		})
		if errors.Is(txErr, errAuthIdentitySignupRace) || errors.Is(txErr, ErrEmailAlreadyTaken) {
			if winner, lookupErr := GetUserByAuthIdentity(AuthIdentityProviderEmail, email); lookupErr == nil && NormalizeEmail(winner.Email) == email {
				return winner, false, nil
			}
			if raceUser != nil {
				bound, bindErr := bindIdentityToExistingUser(raceUser, AuthIdentityProviderEmail, email, meta, "")
				return bound, false, bindErr
			}
			if existing, existingErr := GetUniqueUserByEmail(email); existingErr == nil {
				bound, bindErr := bindIdentityToExistingUser(existing, AuthIdentityProviderEmail, email, meta, "")
				return bound, false, bindErr
			} else if errors.Is(existingErr, ErrEmailAmbiguous) {
				return nil, false, ErrEmailAmbiguous
			} else if errors.Is(txErr, ErrEmailAlreadyTaken) && errors.Is(existingErr, ErrEmailNotFound) {
				// Soft-deleted user holds the email per Unscoped emailQuery in InsertWithTx.
				return nil, false, ErrAuthIdentityDeleted
			}
			continue
		}
		if txErr != nil {
			return nil, false, txErr
		}
		created = candidate
		break
	}
	if created == nil {
		return nil, false, ErrAuthIdentityAlreadyBound
	}
	created.FinalizeOAuthUserCreation(0, onSignup)
	return created, true, nil
}

// FindOrCreateUserByGoogleIdentity resolves a verified Google subject against
// user_auth_identities(google), legacy users.oidc_id (only when linkOidcID is
// true so non-Google OIDC subjects cannot collide), or a unique verified email
// match (failing closed on ambiguity), otherwise creates a new account.
func FindOrCreateUserByGoogleIdentity(subject, verifiedEmail, defaultDisplayName, meta string, linkOidcID bool, onSignup func(int)) (*User, bool, error) {
	subject = strings.TrimSpace(subject)
	email := NormalizeEmail(verifiedEmail)
	if subject == "" {
		return nil, false, ErrAuthIdentityInvalid
	}
	displayName := truncateRunes(defaultDisplayName, 20)
	if displayName == "" {
		displayName = "Google User"
	}

	user, err := GetUserByAuthIdentity(AuthIdentityProviderGoogle, subject)
	if err == nil {
		return user, false, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, err
	}

	if linkOidcID {
		existingByOidc, oidcErr := getUniqueUserByOidcID(subject)
		if oidcErr == nil {
			bound, bindErr := bindIdentityToExistingUser(existingByOidc, AuthIdentityProviderGoogle, subject, meta, "")
			return bound, false, bindErr
		}
		if !errors.Is(oidcErr, gorm.ErrRecordNotFound) {
			return nil, false, oidcErr
		}
	}

	if email != "" {
		existingByEmail, emailErr := GetUniqueUserByEmail(email)
		if emailErr == nil {
			maybeOidc := ""
			if linkOidcID {
				maybeOidc = subject
			}
			bound, bindErr := bindIdentityToExistingUser(existingByEmail, AuthIdentityProviderGoogle, subject, meta, maybeOidc)
			return bound, false, bindErr
		}
		if errors.Is(emailErr, ErrEmailAmbiguous) {
			return nil, false, ErrEmailAmbiguous
		}
		if !errors.Is(emailErr, ErrEmailNotFound) {
			return nil, false, emailErr
		}
	}

	if !common.RegisterEnabled {
		return nil, false, ErrAuthIdentityRegDisabled
	}

	var created *User
	for range 3 {
		username, genErr := generateAuthUsername("ggl_")
		if genErr != nil {
			return nil, false, genErr
		}
		candidate := &User{
			Username:    username,
			Email:       email,
			DisplayName: displayName,
			Role:        common.RoleCommonUser,
			Status:      common.UserStatusEnabled,
		}
		var raceUser *User
		txErr := DB.Transaction(func(tx *gorm.DB) error {
			if email != "" {
				// Lock normalized email before first read for MySQL REPEATABLE READ safety.
				if err := lockNormalizedEmail(tx, email); err != nil {
					return err
				}
				existingInTx, txEmailErr := getUniqueUserByEmailWithTx(tx, email)
				if txEmailErr == nil {
					raceUser = existingInTx
					return errAuthIdentitySignupRace
				}
				if errors.Is(txEmailErr, ErrEmailAmbiguous) {
					return ErrEmailAmbiguous
				}
				if !errors.Is(txEmailErr, ErrEmailNotFound) {
					return txEmailErr
				}
			}
			if linkOidcID {
				used, oidcErr := isOidcIDUsedWithTx(tx, subject, 0)
				if oidcErr != nil {
					return oidcErr
				}
				if used {
					return errAuthIdentitySignupRace
				}
				candidate.OidcId = subject
			}
			if err := candidate.InsertWithTx(tx, 0); err != nil {
				return err
			}
			now := time.Now().Unix()
			record := UserAuthIdentity{
				UserId:     candidate.Id,
				Provider:   AuthIdentityProviderGoogle,
				Subject:    subject,
				Meta:       meta,
				VerifiedAt: now,
			}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&record).Error; err != nil {
				return err
			}
			var owner UserAuthIdentity
			if err := tx.Where("provider = ? AND subject = ?", AuthIdentityProviderGoogle, subject).First(&owner).Error; err != nil {
				return errAuthIdentitySignupRace
			}
			if owner.UserId != candidate.Id {
				return errAuthIdentitySignupRace
			}
			if constant.GenerateDefaultToken {
				if _, err := EnsureDefaultGatewayTokenWithTx(tx, candidate.Id, displayName+" default token"); err != nil {
					return err
				}
			}
			return nil
		})
		if errors.Is(txErr, errAuthIdentitySignupRace) || errors.Is(txErr, ErrEmailAlreadyTaken) {
			winner, lookupErr := GetUserByAuthIdentity(AuthIdentityProviderGoogle, subject)
			if lookupErr == nil {
				return winner, false, nil
			}
			if linkOidcID {
				existingByOidc, oidcErr := getUniqueUserByOidcID(subject)
				if oidcErr == nil {
					bound, bindErr := bindIdentityToExistingUser(existingByOidc, AuthIdentityProviderGoogle, subject, meta, "")
					return bound, false, bindErr
				}
				if !errors.Is(oidcErr, gorm.ErrRecordNotFound) {
					return nil, false, oidcErr
				}
			}
			if raceUser != nil {
				maybeOidc := ""
				if linkOidcID {
					maybeOidc = subject
				}
				bound, bindErr := bindIdentityToExistingUser(raceUser, AuthIdentityProviderGoogle, subject, meta, maybeOidc)
				return bound, false, bindErr
			}
			if email != "" {
				if existing, existingErr := GetUniqueUserByEmail(email); existingErr == nil {
					maybeOidc := ""
					if linkOidcID {
						maybeOidc = subject
					}
					bound, bindErr := bindIdentityToExistingUser(existing, AuthIdentityProviderGoogle, subject, meta, maybeOidc)
					return bound, false, bindErr
				} else if errors.Is(existingErr, ErrEmailAmbiguous) {
					return nil, false, ErrEmailAmbiguous
				} else if errors.Is(txErr, ErrEmailAlreadyTaken) && errors.Is(existingErr, ErrEmailNotFound) {
					return nil, false, ErrAuthIdentityDeleted
				}
			}
			continue
		}
		if txErr != nil {
			return nil, false, txErr
		}
		created = candidate
		break
	}
	if created == nil {
		return nil, false, ErrAuthIdentityAlreadyBound
	}
	created.FinalizeOAuthUserCreation(0, onSignup)
	return created, true, nil
}
