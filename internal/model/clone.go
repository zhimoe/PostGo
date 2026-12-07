package model

import "slices"

// CloneKVs returns a copy of a key/value table.
func CloneKVs(vs []KV) []KV { return slices.Clone(vs) }

// CloneRequest returns a deep copy of a request.
func CloneRequest(r Request) Request {
	r.Params = CloneKVs(r.Params)
	r.Headers = CloneKVs(r.Headers)
	r.Body.Data = slices.Clone(r.Body.Data)
	r.Body.FormData = CloneKVs(r.Body.FormData)
	r.Body.URLEncoded = CloneKVs(r.Body.URLEncoded)
	if r.Settings.FollowRedirects != nil {
		r.Settings.FollowRedirects = new(*r.Settings.FollowRedirects)
	}
	if r.Settings.VerifyTLS != nil {
		r.Settings.VerifyTLS = new(*r.Settings.VerifyTLS)
	}
	return r
}

// CloneItem returns a deep copy of a folder or request.
func CloneItem(it Item) Item {
	if it.Auth != nil {
		it.Auth = new(*it.Auth)
	}
	if it.Items != nil {
		items := make([]Item, len(it.Items))
		for i, child := range it.Items {
			items[i] = CloneItem(child)
		}
		it.Items = items
	}
	if it.Request != nil {
		r := CloneRequest(*it.Request)
		it.Request = &r
	}
	return it
}

// CloneItems returns a deep copy of a list of items.
func CloneItems(items []Item) []Item {
	if items == nil {
		return nil
	}
	out := make([]Item, len(items))
	for i, it := range items {
		out[i] = CloneItem(it)
	}
	return out
}

// CloneCollection returns a deep copy of a collection.
func CloneCollection(c Collection) Collection {
	if c.Auth != nil {
		c.Auth = new(*c.Auth)
	}
	c.Variables = CloneKVs(c.Variables)
	c.Items = CloneItems(c.Items)
	return c
}

// CloneCollections returns a deep copy of a list of collections.
func CloneCollections(cs []Collection) []Collection {
	if cs == nil {
		return nil
	}
	out := make([]Collection, len(cs))
	for i, c := range cs {
		out[i] = CloneCollection(c)
	}
	return out
}

// CloneEnvironment returns a deep copy of an environment.
func CloneEnvironment(e Environment) Environment {
	e.Variables = CloneKVs(e.Variables)
	return e
}

// CloneResponse returns a deep copy of a response.
func CloneResponse(r *Response) *Response {
	if r == nil {
		return nil
	}
	cp := *r
	cp.Headers = make([]HeaderValue, len(r.Headers))
	for i, h := range r.Headers {
		cp.Headers[i] = HeaderValue{Name: h.Name, Values: slices.Clone(h.Values)}
	}
	cp.Cookies = slices.Clone(r.Cookies)
	cp.Redirects = slices.Clone(r.Redirects)
	cp.Warnings = slices.Clone(r.Warnings)
	return &cp
}

// CloneWorkspace returns a deep copy of a workspace.
func CloneWorkspace(w Workspace) Workspace {
	out := w
	out.Settings.TLSProfiles = slices.Clone(w.Settings.TLSProfiles)
	out.Collections = CloneCollections(w.Collections)
	out.Environments = make([]Environment, len(w.Environments))
	for i, e := range w.Environments {
		out.Environments[i] = CloneEnvironment(e)
	}
	out.Globals = CloneKVs(w.Globals)
	out.RecentHTTP = slices.Clone(w.RecentHTTP)
	out.History = make([]HistoryEntry, len(w.History))
	for i, h := range w.History {
		out.History[i] = h
		out.History[i].Request = CloneRequest(h.Request)
		out.History[i].Response = CloneResponse(h.Response)
	}
	return out
}
