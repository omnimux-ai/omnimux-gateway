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
	AuthIdentityProviderWeChatUnionID = "wechat_unionid"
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

// UserAuthIdentitySummary returns non-secret binding status for GetSelf / login DTOs.
func UserAuthIdentitySummary(userId int) (phoneMasked string, wechatOpenBound bool, appleBound bool) {
	if userId <= 0 || DB == nil {
		return "", false, false
	}
	rows, err := GetUserAuthIdentitiesByUserId(userId)
	if err != nil {
		return "", false, false
	}
	for _, row := range rows {
		switch row.Provider {
		case AuthIdentityProviderPhone:
			phoneMasked = MaskPhoneE164(row.Subject)
		case AuthIdentityProviderWeChatUnionID:
			wechatOpenBound = true
		case AuthIdentityProviderApple:
			appleBound = true
		}
	}
	return phoneMasked, wechatOpenBound, appleBound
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
