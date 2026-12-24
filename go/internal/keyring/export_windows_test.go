package keyring

// RawItem is a stored item's blob, user name, alias and comment.
func RawItem(service, user string) ([]any, error) {
	item, err := read(service, user)
	return []any{item.secret, item.userName, item.alias, item.comment}, err
}
