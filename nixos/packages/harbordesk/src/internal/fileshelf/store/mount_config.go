package store

import "encoding/json"

func (m *Mount) Parse115Config() MountConfig115 {
	var c MountConfig115
	_ = json.Unmarshal([]byte(m.ConfigJSON), &c)
	if c.RootCID == "" {
		c.RootCID = "0"
	}
	return c
}

func (m *Mount) ParseSMBConfig() MountConfigSMB {
	var c MountConfigSMB
	_ = json.Unmarshal([]byte(m.ConfigJSON), &c)
	if c.Port <= 0 {
		c.Port = 445
	}
	return c
}

// PublicMeta returns safe non-secret mount metadata for API responses.
func (m *Mount) PublicMeta() map[string]any {
	switch m.Kind {
	case MountKind115:
		c := m.Parse115Config()
		return map[string]any{
			"rootCid":     c.RootCID,
			"redirect302": c.Redirect302,
			"accountId":   c.AccountID,
			"accountName": c.AccountName,
			"hasCookie":   c.Cookie != "",
		}
	case MountKindSMB:
		c := m.ParseSMBConfig()
		return map[string]any{
			"host":        c.Host,
			"port":        c.Port,
			"share":       c.Share,
			"username":    c.Username,
			"domain":      c.Domain,
			"basePath":    c.BasePath,
			"hasPassword": c.Password != "",
		}
	default:
		return map[string]any{}
	}
}
