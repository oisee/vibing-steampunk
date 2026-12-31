package adt

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// AMC applications (object type SAMC, transaction SAMC) define ABAP Messaging
// Channels: who may send on a channel, and who may bind an APC WebSocket to
// it. ADT edits them as "blue" objects under
// /sap/bc/adt/uc_object_type_group/samc, the definition being an asXML
// document at source/main.

const amcCollection = "/sap/bc/adt/uc_object_type_group/samc"

// AMCApplicationURL is the ADT URI of an AMC application.
func AMCApplicationURL(name string) string {
	return amcCollection + "/" + strings.ToLower(name)
}

// UpsertAMCApplication creates the AMC application name in package pkg when it
// does not exist, writes its definition (the asXML document of channels and
// authorities) and activates it.
func (c *Client) UpsertAMCApplication(ctx context.Context, name, description, pkg, definition string) error {
	bo := channelTypes["SAMC"]
	bo.opName = "UpsertAMCApplication"
	return c.upsertBlueObject(ctx, bo, name, description, pkg, "", definition)
}

// channelTypes are the push and messaging channel types ADT edits as blue
// objects, by object type.
var channelTypes = map[string]blueObject{
	"SAMC": {collection: amcCollection, adtType: "SAMC", label: "AMC application"},
	"SAPC": {collection: apcCollection, adtType: "SAPC", label: "APC application"},
}

// GetChannelDefinition reads the definition of an AMC or APC application
// (objectType SAMC or SAPC): the asXML document UpsertChannelDefinition writes.
func (c *Client) GetChannelDefinition(ctx context.Context, objectType, name string) (string, error) {
	bo, ok := channelTypes[objectType]
	if !ok {
		return "", fmt.Errorf("unsupported channel type: %s (supported: SAMC, SAPC)", objectType)
	}
	if err := c.checkSafety(OpRead, "GetChannelDefinition"); err != nil {
		return "", err
	}
	resp, err := c.transport.Request(ctx, bo.url(name)+"/source/main", &RequestOptions{
		Method: http.MethodGet,
		Accept: blueDefinitionType,
	})
	if err != nil {
		return "", fmt.Errorf("reading %s %s: %w", bo.label, name, err)
	}
	return string(resp.Body), nil
}

// UpsertChannelDefinition writes the definition of an AMC or APC application
// and activates it. pkg is needed only when the object does not exist yet.
func (c *Client) UpsertChannelDefinition(ctx context.Context, objectType, name, description, pkg, transport, definition string) error {
	bo, ok := channelTypes[objectType]
	if !ok {
		return fmt.Errorf("unsupported channel type: %s (supported: SAMC, SAPC)", objectType)
	}
	bo.opName = "UpsertChannelDefinition"
	return c.upsertBlueObject(ctx, bo, name, description, pkg, transport, definition)
}

// blueObject is a "blue" workbench object type ADT edits under
// /sap/bc/adt/uc_object_type_group/<type>: a header created by POST, an
// asXML definition at source/main.
type blueObject struct {
	collection string // ADT collection URI
	adtType    string // adtcore:type, e.g. SAMC
	label      string // for messages, e.g. "AMC application"
	opName     string // for the safety checks
}

// blueDefinitionType is the media type of the asXML definition at source/main.
const blueDefinitionType = "application/vnd.sap.adt.blueasxml.v1+xml"

func (bo blueObject) url(name string) string {
	return bo.collection + "/" + url.PathEscape(strings.ToLower(strings.TrimSpace(name)))
}

// upsertBlueObject creates the object name in package pkg when it does not
// exist, writes its definition and activates it. Without a transport the
// write goes under the request the lock is bound to, if any.
func (c *Client) upsertBlueObject(ctx context.Context, bo blueObject, name, description, pkg, transport, definition string) error {
	name = strings.ToUpper(strings.TrimSpace(name))
	objectURL := bo.url(name)
	if err := c.checkSafety(OpUpdate, bo.opName); err != nil {
		return err
	}
	if pkg != "" {
		if err := c.checkPackageSafety(pkg); err != nil {
			return err
		}
	}
	if err := c.checkTransportableEdit(transport, bo.opName); err != nil {
		return err
	}

	existing, err := c.transport.Request(ctx, objectURL, &RequestOptions{
		Method: http.MethodGet,
		Accept: "application/vnd.sap.adt.blues.v1+xml",
	})
	switch {
	case err == nil:
		// The object exists: it is written where it is, not in pkg, so its own
		// package has to pass the allowlist. An unreadable package refuses.
		if len(c.config.Safety.AllowedPackages) > 0 {
			current := ""
			if existing != nil {
				current = packageRefOf(existing.Body)
			}
			if current == "" {
				return fmt.Errorf("%s %s exists, but its package could not be read; refusing the write", bo.label, name)
			}
			if err := c.checkPackageSafety(current); err != nil {
				return err
			}
		}
	case IsNotFoundError(err):
		if pkg == "" {
			return fmt.Errorf("%s %s does not exist; name a package to create it", bo.label, name)
		}
		if err = c.checkSafety(OpCreate, bo.opName); err != nil {
			return err
		}
		body := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<blue:blueSource xmlns:blue="http://www.sap.com/wbobj/blue" xmlns:adtcore="http://www.sap.com/adt/core" adtcore:description="%s" adtcore:name="%s" adtcore:type="%s" adtcore:masterLanguage="EN">
  <adtcore:packageRef adtcore:name="%s"/>
</blue:blueSource>`, escapeXML(description), escapeXML(name), bo.adtType, escapeXML(pkg))
		if _, err = c.transport.Request(ctx, bo.collection, &RequestOptions{
			Method:      http.MethodPost,
			Query:       corrNrQuery(transport),
			Body:        []byte(body),
			ContentType: "application/vnd.sap.adt.blues.v1+xml",
		}); err != nil {
			return fmt.Errorf("creating %s %s: %w", bo.label, name, err)
		}
	default:
		return fmt.Errorf("reading %s %s: %w", bo.label, name, err)
	}

	lock, err := c.LockObject(ctx, objectURL, "MODIFY", transport)
	if err != nil {
		return fmt.Errorf("locking %s %s: %w", bo.label, name, err)
	}
	// Read the package again under the lock: the object could have moved
	// between the first check and the LOCK. Nothing is written on a refusal.
	if len(c.config.Safety.AllowedPackages) > 0 {
		if gerr := c.blueObjectPackageUnderLock(ctx, bo, name, objectURL); gerr != nil {
			if advice := c.holdLock(objectURL, lock.LockHandle).release(ctx); advice != "" {
				return fmt.Errorf("%w — %s", gerr, advice)
			}
			return gerr
		}
	}
	transport, err = c.resolveWriteTransport(transport, lock.CorrNr, bo.opName)
	if err != nil {
		if advice := c.holdLock(objectURL, lock.LockHandle).release(ctx); advice != "" {
			return fmt.Errorf("%w — %s", err, advice)
		}
		return err
	}
	query := corrNrQuery(transport)
	query.Set("lockHandle", lock.LockHandle)
	_, werr := c.transport.Request(ctx, objectURL+"/source/main", &RequestOptions{
		Method:      http.MethodPut,
		Query:       query,
		Body:        []byte(definition),
		ContentType: blueDefinitionType,
		Stateful:    true,
	})
	held := c.holdLock(objectURL, lock.LockHandle)
	if werr != nil {
		// Released on a detached, bounded context: the write may have failed
		// because ctx ended. A lock that cannot be released is reported.
		if advice := held.release(ctx); advice != "" {
			return fmt.Errorf("writing %s %s: %w — %s", bo.label, name, werr, advice)
		}
		return fmt.Errorf("writing %s %s: %w", bo.label, name, werr)
	}
	if uerr := held.unlock(ctx); uerr != nil {
		// ctx may have ended with the PUT; retry detached before giving up.
		if advice := held.release(ctx); advice != "" {
			return fmt.Errorf("unlocking %s %s: %w — %s", bo.label, name, uerr, advice)
		}
	}
	res, err := c.Activate(ctx, objectURL, name)
	if err != nil {
		return fmt.Errorf("activating %s %s: %w", bo.label, name, err)
	}
	if aerr := ActivationResultError(res); aerr != nil {
		return fmt.Errorf("activating %s %s: %w", bo.label, name, aerr)
	}
	return nil
}

func corrNrQuery(transport string) url.Values {
	query := url.Values{}
	if transport != "" {
		query.Set("corrNr", transport)
	}
	return query
}

// blueObjectPackageUnderLock reads the object's package in the session of the
// lock just taken and checks it against the allowlist; an unreadable package
// refuses.
func (c *Client) blueObjectPackageUnderLock(ctx context.Context, bo blueObject, name, objectURL string) error {
	resp, err := c.transport.Request(ctx, objectURL, &RequestOptions{
		Method:   http.MethodGet,
		Accept:   "application/vnd.sap.adt.blues.v1+xml",
		Stateful: true,
	})
	if err != nil {
		return fmt.Errorf("reading the package of %s %s under the lock: %w", bo.label, name, err)
	}
	current := packageRefOf(resp.Body)
	if current == "" {
		return fmt.Errorf("%s %s: its package could not be read under the lock; refusing the write", bo.label, name)
	}
	return c.checkPackageSafety(current)
}
