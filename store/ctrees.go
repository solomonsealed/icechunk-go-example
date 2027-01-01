package store

// CTrees' global aboveground biomass at 100 m, 2000–2025, on S3.
const (
	Bucket = "ctrees-agb-100m-global"
	Prefix = "agb_100m_global"
	Region = "us-west-2"
	// Snapshot is the state of the ard-overviews branch that the example
	// shows, so that it always shows the same numbers. That branch has the
	// scale of the values and overviews of 5x, 25x, 125x and 625x.
	Snapshot = "Q0GD2YB5Y727KYMGCW70"
)

// Attributes credit CTrees in the store, with the names of the CF
// conventions: the data is under CC BY 4.0.
var Attributes = map[string]any{
	"title":       "CTrees global aboveground biomass 100 m, 2000–2025",
	"institution": "CTrees",
	"license":     "CC-BY-4.0",
	"source":      "s3://" + Bucket + "/" + Prefix,
	"references":  "https://doi.org/10.31223/X5KJ4Q",
}
