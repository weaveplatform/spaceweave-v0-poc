package api

// KeyType is what a condition key holds.
type KeyType string

// Key types.
const (
	KeyString KeyType = "String"
	KeyDate   KeyType = "Date"
	KeyBool   KeyType = "Bool"
	KeyMulti  KeyType = "ArrayOfString"
)

// Key is a condition key every request carries.
type Key struct {
	Name        string  `json:"name"`
	Type        KeyType `json:"type"`
	Description string  `json:"description"`
}

// ConditionKeys are the global condition keys, as aws:CurrentTime and friends.
var ConditionKeys = []Key{
	{"sw:CurrentTime", KeyDate, "When the request is made"},
	{"sw:PrincipalType", KeyString, "user, application or anonymous"},
	{"sw:AuthMethod", KeyString, "session, token or anonymous: how the caller signed in"},
	{"sw:PrincipalSrn", KeyString, "The caller's SRN"},
	{"sw:PrincipalGroups", KeyMulti, "The ids of the groups the caller is in"},
	{"sw:SecureTransport", KeyBool, "Whether the request came over HTTPS"},
}

// Operator is a condition operator and the key types it reads.
type Operator struct {
	Name string    `json:"name"`
	For  []KeyType `json:"keyTypes"`
}

// ConditionOperators are the condition operators: a small subset of IAM's.
var ConditionOperators = []Operator{
	{"StringEquals", []KeyType{KeyString, KeyMulti}},
	{"StringNotEquals", []KeyType{KeyString, KeyMulti}},
	{"StringLike", []KeyType{KeyString, KeyMulti}},
	{"StringNotLike", []KeyType{KeyString, KeyMulti}},
	{"Bool", []KeyType{KeyBool}},
	{"DateGreaterThan", []KeyType{KeyDate}},
	{"DateLessThan", []KeyType{KeyDate}},
}
