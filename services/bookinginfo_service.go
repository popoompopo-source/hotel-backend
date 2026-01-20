package services

import (
	"errors"
	"strings"
	"time"

	"hotel-backend/models"
	"hotel-backend/utils"

	"gorm.io/gorm"
)

// BookingInfoService handles BookingInfo persistence and logic.
type BookingInfoService struct {
	DB *gorm.DB
}

// NewBookingInfoService constructor
func NewBookingInfoService(db *gorm.DB) *BookingInfoService {
	return &BookingInfoService{DB: db}
}

// SaveBookingInfo saves or updates a BookingInfo
func (s *BookingInfoService) SaveBookingInfo(info models.BookingInfo) error {
	return s.DB.Save(&info).Error
}

// GetByID returns a BookingInfo by id
func (s *BookingInfoService) GetByID(id uint) (models.BookingInfo, error) {
	var info models.BookingInfo
	err := s.DB.First(&info, id).Error
	return info, err
}

// GetInfoByToken returns BookingInfo by token
func (s *BookingInfoService) GetInfoByToken(token string) (models.BookingInfo, error) {
	var info models.BookingInfo
	err := s.DB.Where("token = ?", token).First(&info).Error
	return info, err
}

func (s *BookingInfoService) Delete(id uint) error {
	// ❌ ห้ามลบ booking_info
	return nil
}

// FindByCodeWithExpiry:
// - Try to find a non-expired booking_info first.
// - If not found, try to find any (including expired) so caller can tell "found but expired".
func (s *BookingInfoService) FindByCodeWithExpiry(code string, codeNoDash string) (models.BookingInfo, bool, error) {
	var bi models.BookingInfo
	now := time.Now().UTC()

	c := strings.ToUpper(strings.TrimSpace(code))
	cNo := strings.ToUpper(strings.TrimSpace(codeNoDash))

	// 1) non-expired match
	err := s.DB.
		Table("booking_infos").
		Select("booking_infos.*").
		Joins("JOIN bookings ON bookings.id = booking_infos.booking_id").
		Joins("JOIN customers ON customers.id = bookings.customer_id").
		Where("(booking_infos.checkin_code = ? OR booking_infos.checkin_code = ?)", c, cNo).
		Where("(booking_infos.code_expires_at IS NULL OR booking_infos.code_expires_at > ?)", now).
		Where("booking_infos.deleted_at IS NULL").
		Order("booking_infos.id").
		First(&bi).Error
	if err == nil {
		return bi, false, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return models.BookingInfo{}, false, err
	}

	// 2) find any (maybe expired)
	var any models.BookingInfo
	err2 := s.DB.
		Table("booking_infos").
		Select("booking_infos.*").
		Joins("JOIN bookings ON bookings.id = booking_infos.booking_id").
		Joins("JOIN customers ON customers.id = bookings.customer_id").
		Where("(booking_infos.checkin_code = ? OR booking_infos.checkin_code = ?)", c, cNo).
		Where("booking_infos.deleted_at IS NULL").
		Order("booking_infos.id").
		First(&any).Error
	if err2 == nil {
		return any, true, nil
	}
	if errors.Is(err2, gorm.ErrRecordNotFound) {
		return models.BookingInfo{}, false, gorm.ErrRecordNotFound
	}
	return models.BookingInfo{}, false, err2
}

// ExtendExpiry extends CodeExpiresAt by minutes and returns new expiry time.
func (s *BookingInfoService) ExtendExpiry(bookingInfoId uint, minutes int) (*time.Time, error) {
	var bi models.BookingInfo
	if err := s.DB.First(&bi, bookingInfoId).Error; err != nil {
		return nil, err
	}
	newExpiry := time.Now().UTC().Add(time.Duration(minutes) * time.Minute)
	bi.CodeExpiresAt = &newExpiry
	if err := s.DB.Save(&bi).Error; err != nil {
		return nil, err
	}
	return &newExpiry, nil
}

// InitiateCheckIn creates BookingInfo records per room and sends a check-in email.
// Enhanced: if an active BookingInfo already exists, return it with error "checkin_already_initiated".
func (s *BookingInfoService) InitiateCheckIn(bookingID uint) ([]models.BookingInfo, error) {
	var booking models.Booking
	if err := s.DB.Preload("Customer").Preload("Rooms.Room").Preload("Room").First(&booking, bookingID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("booking_not_found")
		}
		return nil, err
	}

	// If booking already checked in
	if strings.EqualFold(booking.Status, "Checked-In") || strings.EqualFold(booking.Status, "CHECKED-IN") {
		return nil, errors.New("already_checked_in")
	}

	// Look for existing active BookingInfo (not deleted and not expired)
	var existing models.BookingInfo
	now := time.Now().UTC()
	err := s.DB.
		Where("booking_id = ? AND deleted_at IS NULL", bookingID).
		Where("(code_expires_at IS NULL OR code_expires_at > ?) OR (expires_at IS NULL OR expires_at > ?)", now, now).
		Order("id desc").
		First(&existing).Error
	if err == nil {
		// found existing active session
		return []models.BookingInfo{existing}, errors.New("checkin_already_initiated")
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	type roomEntry struct {
		bookingRoomID *uint
		roomInfo      utils.RoomInfo
	}
	roomEntries := []roomEntry{}
	if len(booking.Rooms) > 0 {
		for _, br := range booking.Rooms {
			num := ""
			typ := ""
			if br.Room.ID != 0 {
				num = strings.TrimSpace(br.Room.RoomCode)
				if num == "" {
					num = strings.TrimSpace(br.Room.RoomNumber)
				}
				typ = strings.TrimSpace(br.Room.Type)
			}
			brID := br.ID
			roomEntries = append(roomEntries, roomEntry{
				bookingRoomID: &brID,
				roomInfo:      utils.RoomInfo{Number: num, Type: typ},
			})
		}
	} else if booking.Room.ID != 0 {
		num := strings.TrimSpace(booking.Room.RoomCode)
		if num == "" {
			num = strings.TrimSpace(booking.Room.RoomNumber)
		}
		roomEntries = append(roomEntries, roomEntry{
			bookingRoomID: nil,
			roomInfo:      utils.RoomInfo{Number: num, Type: strings.TrimSpace(booking.Room.Type)},
		})
	}

	createdInfos := make([]models.BookingInfo, 0, len(roomEntries))
	emailRooms := make([]utils.CheckinRoomLink, 0, len(roomEntries))

	for _, entry := range roomEntries {
		token, genErr := utils.GenerateSecureToken(32)
		if genErr != nil {
			return nil, genErr
		}
		rawCode, cErr := utils.GenerateCheckinCode(12)
		if cErr != nil {
			return nil, cErr
		}
		formatted, fErr := utils.GenerateFormattedCheckinCode(rawCode)
		if fErr != nil {
			return nil, fErr
		}

		var expiresAt *time.Time
		var codeExpires *time.Time
		if strings.ToLower(utils.EnvOrDefault("CHECKIN_CODE_NEVER_EXPIRE", "false")) != "true" {
			t := time.Now().UTC().Add(7 * 24 * time.Hour)
			codeExpires = &t
		}

		bookingInfo := models.BookingInfo{
			BookingID:     bookingID,
			BookingRoomID: entry.bookingRoomID,
			Token:         token,
			CheckinCode:   formatted,
			Status:        "INITIATED",
			EmailStatus:   "PENDING",
			ExpiresAt:     expiresAt,
			CodeExpiresAt: codeExpires,
			GuestEmail:    booking.Customer.Email,
			GuestLastName: booking.Customer.FullName,
		}

		if err := s.DB.Create(&bookingInfo).Error; err != nil {
			return nil, err
		}

		createdInfos = append(createdInfos, bookingInfo)

		frontendURL := utils.EnvOrDefault("FRONTEND_URL", "http://localhost:3000")
		checkinLink := utils.BuildCheckinLink(frontendURL, token, true)
		if bookingInfo.BookingRoomID != nil {
			checkinLink = utils.AppendBookingRoomIDParam(checkinLink, *bookingInfo.BookingRoomID)
		}

		emailRooms = append(emailRooms, utils.CheckinRoomLink{
			Room:             entry.roomInfo,
			CheckinLink:      checkinLink,
			ConfirmationCode: bookingInfo.CheckinCode,
		})
	}

	checkInStr := ""
	checkOutStr := ""

	if err := utils.SendCheckInLinksEmailMulti(
		booking.Customer.Email,
		booking.ReferenceCode,
		booking.Customer.FullName,
		emailRooms,
		checkInStr,
		checkOutStr,
	); err != nil {
		for _, info := range createdInfos {
			_ = s.DB.Model(&models.BookingInfo{}).Where("id = ?", info.ID).Update("email_status", "FAILED").Error
		}
		return createdInfos, errors.New("email_send_failed")
	}

	for _, info := range createdInfos {
		_ = s.DB.Model(&models.BookingInfo{}).Where("id = ?", info.ID).Update("email_status", "SENT").Error
	}
	return createdInfos, nil
}
