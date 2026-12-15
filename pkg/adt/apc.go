package adt

import (
	"context"
	"strings"
)

// APC applications (object type SAPC, transaction SAPC) bind an ABAP Push
// Channel -- a WebSocket endpoint under /sap/bc/apc/<namespace>/<name> -- to
// its handler class. ADT edits them as blue objects, like AMC applications.

const apcCollection = "/sap/bc/adt/uc_object_type_group/sapc"

// APCApplicationURL is the ADT URI of an APC application.
func APCApplicationURL(name string) string {
	return apcCollection + "/" + strings.ToLower(name)
}

// UpsertAPCApplication creates the APC application name in package pkg when it
// does not exist, writes its definition (the asXML document naming the path,
// the handler class and whether it is stateful) and activates it.
func (c *Client) UpsertAPCApplication(ctx context.Context, name, description, pkg, definition string) error {
	return c.upsertBlueObject(ctx, blueObject{collection: apcCollection, adtType: "SAPC", label: "APC application",
		opName: "UpsertAPCApplication"}, name, description, pkg, definition)
}
