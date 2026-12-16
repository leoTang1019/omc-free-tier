package opencodezen

func setHostAuthDir(dir string) {
	host.AuthDir = func() string { return dir }
}

func setAuthDir(dir string) {
	setHostAuthDir(dir)
}
