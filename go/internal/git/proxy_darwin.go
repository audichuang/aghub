package git

func systemProxy() SystemProxy { return parseScutil(runScutil()) }
