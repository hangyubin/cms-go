package model

// Type 分类表 (mac_type)
type Type struct {
	TypeID     int    `gorm:"column:type_id;primaryKey;autoIncrement" json:"type_id"`
	TypeName   string `gorm:"column:type_name;size:60" json:"type_name"`
	TypeEn     string `gorm:"column:type_en;size:60" json:"type_en"`
	TypeSort   int    `gorm:"column:type_sort" json:"type_sort"`
	TypeMid    int    `gorm:"column:type_mid" json:"type_mid"` // 1=vod 2=art 8=actor 12=manga
	TypePid    int    `gorm:"column:type_pid" json:"type_pid"`
	TypeStatus int    `gorm:"column:type_status" json:"type_status"`
	TypeKey    string `gorm:"column:type_key;size:255" json:"type_key"`
	TypeDes    string `gorm:"column:type_des;size:255" json:"type_des"`
	TypeTitle  string `gorm:"column:type_title;size:255" json:"type_title"`
	TypeLogo   string `gorm:"column:type_logo;size:255" json:"type_logo"`
	TypePic    string `gorm:"column:type_pic;size:255" json:"type_pic"`
}

func (Type) TableName() string { return TableName("type") }
