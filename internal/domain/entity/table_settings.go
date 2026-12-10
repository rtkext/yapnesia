package entity

type DateMode string

const (
	DateTimestamp DateMode = "timestamp"
	DateRelative  DateMode = "relative"
)

type TableSettings struct {
	Columns        []string
	DateMode       DateMode
	DateFormat     string
	QuotaWidget    bool
	PreviewVisible bool
}
