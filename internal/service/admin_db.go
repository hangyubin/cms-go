package service

// ---------- 数据库管理 ----------

// TableInfo 表信息
type TableInfo struct {
	Name   string  `json:"name"`
	Rows   int64   `json:"rows"`
	SizeMB float64 `json:"size_mb"`
	Engine string  `json:"engine"`
}

// ListTables 列出所有表
func (s *AdminService) ListTables() ([]TableInfo, error) {
	var rows []struct {
		Name   string  `gorm:"column:Name"`
		Engine string  `gorm:"column:Engine"`
		Rows   int64   `gorm:"column:Rows"`
		DataMB float64 `gorm:"column:DataMB"`
	}
	err := s.db.Raw(`SELECT TABLE_NAME AS Name, ENGINE AS Engine, TABLE_ROWS AS Rows,
		ROUND(DATA_LENGTH/1024/1024, 2) AS DataMB
		FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = DATABASE() ORDER BY DATA_LENGTH DESC`).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	list := make([]TableInfo, len(rows))
	for i, r := range rows {
		list[i] = TableInfo{Name: r.Name, Rows: r.Rows, SizeMB: r.DataMB, Engine: r.Engine}
	}
	return list, nil
}

// OptimizeTable 优化表
func (s *AdminService) OptimizeTable(tableName string) error {
	return s.db.Exec("OPTIMIZE TABLE `" + tableName + "`").Error
}

// OptimizeAllTables 优化所有表
func (s *AdminService) OptimizeAllTables() (int, error) {
	tables, err := s.ListTables()
	if err != nil {
		return 0, err
	}
	count := 0
	for _, t := range tables {
		if err := s.OptimizeTable(t.Name); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}
