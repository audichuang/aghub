package api

import (
	"crypto/rand"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"github.com/audichuang/aghub/go/internal/git"
)

// These routes have their own lock and can wait on a keychain dialog, so they
// stay out of the mutation gate.
func init() {
	handle("GET /credentials", listCredentials)
	handle("GET /credentials/source-bindings", listBindings)
	handleUngated("PUT /credentials/source-bindings", bindSource)
	handleUngated("POST /credentials", createCredential)
	handleUngated("DELETE /credentials/{id}", deleteCredential)
}

// credentialView leaves the token out: it is write only.
type credentialView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type bindingView struct {
	Source         string  `json:"source"`
	CredentialID   *string `json:"credentialId"`
	CredentialName *string `json:"credentialName"`
}

func viewBinding(source string, id *string, credentials []credential) bindingView {
	// A source bound before they were stripped can still carry a secret.
	v := bindingView{Source: git.StripSourceCredentials(source), CredentialID: id}
	if id != nil {
		if i := slices.IndexFunc(credentials, func(c credential) bool { return c.ID == *id }); i >= 0 {
			v.CredentialName = &credentials[i].Name
		}
	}
	return v
}

func listCredentials(r *request) (any, error) {
	b, err := r.server.creds.read()
	if err != nil {
		return nil, credentialFailure(err)
	}
	out := []credentialView{}
	for _, c := range b.Credentials {
		out = append(out, credentialView{c.ID, c.Name})
	}
	return out, nil
}

func listBindings(r *request) (any, error) {
	b, err := r.server.creds.read()
	if err != nil {
		return nil, credentialFailure(err)
	}
	out := []bindingView{}
	for _, source := range slices.Sorted(maps.Keys(b.Bindings)) {
		id := b.Bindings[source]
		out = append(out, viewBinding(source, &id, b.Credentials))
	}
	return out, nil
}

func bindSource(r *request) (any, error) {
	body, err := r.decode(object("SourceCredentialBindingRequest",
		field("source", jsonString), field("credentialId", optString)))
	if err != nil {
		return nil, err
	}
	source, id := str(body, "source"), strPtr(body, "credentialId")
	var view bindingView
	err = r.server.creds.update(func(b *bundle) error {
		if err := b.bind(source, id); err != nil {
			return err
		}
		view = viewBinding(source, id, b.Credentials)
		return nil
	})
	if err != nil {
		return nil, credentialFailure(err)
	}
	return view, nil
}

// uuid is a random (version 4) UUID.
func uuid() string {
	var b [16]byte
	rand.Read(b[:]) // never fails
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func createCredential(r *request) (any, error) {
	body, err := r.decode(object("CreateCredentialRequest", field("name", jsonString), field("token", jsonString)))
	if err != nil {
		return nil, err
	}
	c := credential{uuid(), str(body, "name"), str(body, "token")}
	err = r.server.creds.update(func(b *bundle) error {
		if slices.ContainsFunc(b.Credentials, func(o credential) bool { return o.Name == c.Name }) {
			return fail(http.StatusConflict, "CREDENTIAL_NAME_EXISTS", "A credential named '"+c.Name+"' already exists")
		}
		b.Credentials = append(b.Credentials, c)
		return nil
	})
	if err != nil {
		return nil, credentialFailure(err)
	}
	return created{credentialView{c.ID, c.Name}}, nil
}

// deleteCredential drops the credential and its bindings in one write.
func deleteCredential(r *request) (any, error) {
	id := r.params["id"]
	err := r.server.creds.update(func(b *bundle) error {
		b.Credentials = slices.DeleteFunc(b.Credentials, func(c credential) bool { return c.ID == id })
		maps.DeleteFunc(b.Bindings, func(_, bound string) bool { return bound == id })
		return nil
	})
	if err != nil {
		return nil, credentialFailure(err)
	}
	return noContent{}, nil
}
