package adt

import (
	"context"
	"fmt"
	"net/http"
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
	return c.upsertBlueObject(ctx, blueObject{collection: amcCollection, adtType: "SAMC", label: "AMC application",
		opName: "UpsertAMCApplication"}, name, description, pkg, definition)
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

// upsertBlueObject creates the object name in package pkg when it does not
// exist, writes its definition and activates it.
func (c *Client) upsertBlueObject(ctx context.Context, bo blueObject, name, description, pkg, definition string) error {
	name = strings.ToUpper(strings.TrimSpace(name))
	objectURL := bo.collection + "/" + strings.ToLower(name)
	if err := c.checkSafety(OpUpdate, bo.opName); err != nil {
		return err
	}
	if err := c.checkPackageSafety(pkg); err != nil {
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
		if err = c.checkSafety(OpCreate, bo.opName); err != nil {
			return err
		}
		body := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<blue:blueSource xmlns:blue="http://www.sap.com/wbobj/blue" xmlns:adtcore="http://www.sap.com/adt/core" adtcore:description="%s" adtcore:name="%s" adtcore:type="%s" adtcore:masterLanguage="EN">
  <adtcore:packageRef adtcore:name="%s"/>
</blue:blueSource>`, escapeXML(description), escapeXML(name), bo.adtType, escapeXML(pkg))
		if _, err = c.transport.Request(ctx, bo.collection, &RequestOptions{
			Method:      http.MethodPost,
			Body:        []byte(body),
			ContentType: "application/vnd.sap.adt.blues.v1+xml",
		}); err != nil {
			return fmt.Errorf("creating %s %s: %w", bo.label, name, err)
		}
	default:
		return fmt.Errorf("reading %s %s: %w", bo.label, name, err)
	}

	lock, err := c.LockObject(ctx, objectURL, "MODIFY")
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
	_, werr := c.transport.Request(ctx, objectURL+"/source/main", &RequestOptions{
		Method:      http.MethodPut,
		Query:       map[string][]string{"lockHandle": {lock.LockHandle}},
		Body:        []byte(definition),
		ContentType: "application/vnd.sap.adt.blueasxml.v1+xml",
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
