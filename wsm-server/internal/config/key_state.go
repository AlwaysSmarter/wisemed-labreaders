package config

func (k Key) AccessState() string {
	if k.Disabled {
		return "inactive"
	}
	if k.State == "" {
		return "active"
	}
	return k.State
}
