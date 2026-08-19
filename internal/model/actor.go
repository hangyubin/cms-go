package model

// Actor 演员表 (mac_actor)
type Actor struct {
	ActorID        int    `gorm:"column:actor_id;primaryKey;autoIncrement" json:"actor_id"`
	TypeID         int    `gorm:"column:type_id;index" json:"type_id"`
	TypeID1        int    `gorm:"column:type_id_1" json:"type_id_1"`
	ActorName      string `gorm:"column:actor_name;size:255;index" json:"actor_name"`
	ActorEn        string `gorm:"column:actor_en;size:255" json:"actor_en"`
	ActorAlias     string `gorm:"column:actor_alias;size:255" json:"actor_alias"`
	ActorStatus    int    `gorm:"column:actor_status" json:"actor_status"`
	ActorLock      int    `gorm:"column:actor_lock" json:"actor_lock"`
	ActorLetter    string `gorm:"column:actor_letter;size:10" json:"actor_letter"`
	ActorSex       int    `gorm:"column:actor_sex" json:"actor_sex"`
	ActorPic       string `gorm:"column:actor_pic;size:500" json:"actor_pic"`
	ActorBlurb     string `gorm:"column:actor_blurb;size:255" json:"actor_blurb"`
	ActorRemarks   string `gorm:"column:actor_remarks;size:255" json:"actor_remarks"`
	ActorArea      string `gorm:"column:actor_area;size:20" json:"actor_area"`
	ActorHeight    string `gorm:"column:actor_height;size:20" json:"actor_height"`
	ActorWeight    string `gorm:"column:actor_weight;size:20" json:"actor_weight"`
	ActorBirthday  string `gorm:"column:actor_birthday;size:30" json:"actor_birthday"`
	ActorBirtharea string `gorm:"column:actor_birtharea;size:50" json:"actor_birtharea"`
	ActorBlood     string `gorm:"column:actor_blood;size:10" json:"actor_blood"`
	ActorStarsign  string `gorm:"column:actor_starsign;size:10" json:"actor_starsign"`
	ActorSchool    string `gorm:"column:actor_school;size:50" json:"actor_school"`
	ActorWorks     string `gorm:"column:actor_works;size:255" json:"actor_works"`
	ActorTag       string `gorm:"column:actor_tag;size:255" json:"actor_tag"`
	ActorClass     string `gorm:"column:actor_class;size:255" json:"actor_class"`
	ActorHits      int64  `gorm:"column:actor_hits" json:"actor_hits"`
	ActorScore     int    `gorm:"column:actor_score" json:"actor_score"`
	ActorContent   string `gorm:"column:actor_content;type:mediumtext" json:"actor_content"`
	ActorTime      int64  `gorm:"column:actor_time" json:"actor_time"`
	ActorTimeAdd   int64  `gorm:"column:actor_time_add;index" json:"actor_time_add"`
}

func (Actor) TableName() string { return TableName("actor") }
