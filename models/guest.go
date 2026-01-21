package models

import (
	"time"

	"gorm.io/gorm"
)

type Guest struct {
    ID uint `gorm:"primaryKey;autoIncrement" json:"id"`

    CreatedAt time.Time `json:"createdAt"`
    UpdatedAt time.Time `json:"updatedAt"`
    DeletedAt gorm.DeletedAt `gorm:"index" json:"deletedAt"`

    BookingID     *uint `gorm:"index;column:booking_id" json:"booking_id"`
    BookingRoomID *uint `gorm:"index;column:booking_room_id" json:"booking_room_id,omitempty"`

    // 🔹 โหลด Booking พร้อม Room ได้
    Booking Booking `gorm:"foreignKey:BookingID" json:"-"`

    // 🔹 ใช้ส่งค่าไป frontend (ไม่บันทึก DB)
    RoomNumber string `gorm:"-" json:"roomNumber"`

    FullName string `json:"fullName"`

    IsMainGuest bool       `json:"isMainGuest"`
    DateOfBirth *time.Time `json:"dateOfBirth"`

    Gender         string `json:"gender"`
    Nationality    string `json:"nationality"`
    CurrentAddress string `json:"currentAddress"`

    IDType          string `json:"idType"`
    IDNumber        string `json:"idNumber"`
	IDIssuedCountry string `json:"idIssuedCountry"`

	FaceImagePath     string `json:"faceImagePath"`
	DocumentImagePath string `json:"documentImagePath"`
	FaceDriveFileID   string `gorm:"column:face_drive_file_id" json:"faceDriveFileId"`
	FaceDriveViewURL  string `gorm:"column:face_drive_view_url" json:"faceDriveViewUrl"`
	DocumentDriveFileID  string `gorm:"column:document_drive_file_id" json:"documentDriveFileId"`
	DocumentDriveViewURL string `gorm:"column:document_drive_view_url" json:"documentDriveViewUrl"`

    // เพิ่มฟิลด์นี้เพื่อเก็บอีเมล
    Email string `json:"email"`
}
