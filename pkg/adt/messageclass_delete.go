package adt

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// DeleteMessages removes messages from a message class.
//
// ADT deletes only what arrives as mc:deletedmessages; a message left out of
// the PUT stays. Each deleted message is locked on its own (LOCK_MSG) and
// carries that handle, the class is locked for the save, and UNLOCK_ALL
// releases the message locks. sapcli (sap/adt/messageclass.py) and
// mcp-abap-adt-clients (core/messageClass) send the same sequence.
func (c *Client) DeleteMessages(ctx context.Context, name string, numbers []string, transport string) (err error) {
	name = strings.ToUpper(name)
	if len(numbers) == 0 {
		return fmt.Errorf("no message numbers to delete")
	}
	objectURL := messageClassURL(name)
	ctx, err = c.gateAndMark(ctx, MutationContext{
		Op:        OpDelete,
		OpName:    "DeleteMessages",
		ObjectURL: objectURL,
		Transport: transport,
	})
	if err != nil {
		return err
	}

	cur, err := c.readMessageClass(ctx, name, "", false)
	if err != nil {
		return err
	}
	byNumber := make(map[string]MessageClassMessage, len(cur.Messages))
	for _, m := range cur.Messages {
		byNumber[m.Number] = m
	}
	for _, no := range numbers {
		if _, ok := byNumber[no]; !ok {
			return fmt.Errorf("message %s does not exist in message class %s", no, name)
		}
	}

	doc := messageClassHead(cur, cur.Language)
	defer func() {
		if uerr := c.unlockMessages(ctx, objectURL, doc.Deleted); uerr != nil {
			if err == nil {
				err = fmt.Errorf("messages deleted from %s, but the message locks were not released: %w", name, uerr)
			} else {
				err = fmt.Errorf("%w; the message locks were not released: %v", err, uerr)
			}
		}
	}()
	for _, no := range numbers {
		lock, lerr := c.lockForMessage(ctx, objectURL+"/messages/"+no,
			url.Values{"_action": {"LOCK_MSG"}},
			"application/vnd.sap.as+xml;charset=UTF-8;dataname=com.sap.adt.StatusMessage")
		if lerr != nil {
			return fmt.Errorf("locking message %s of %s: %w", no, name, lerr)
		}
		m := byNumber[no]
		doc.Deleted = append(doc.Deleted, messageWrite{Number: no, Text: m.Text, SelfExplanatory: m.SelfExplanatory, LockHandle: lock.LockHandle})
	}
	body, err := marshalMessageClass(doc)
	if err != nil {
		return err
	}

	lock, err := c.lockForMessage(ctx, objectURL,
		url.Values{"_action": {"LOCK"}, "msgNo": {numbers[len(numbers)-1]}, "onSave": {"X"}},
		"application/vnd.sap.as+xml;charset=UTF-8;dataname=com.sap.adt.lock.result")
	if err != nil {
		return fmt.Errorf("locking message class %s: %w", name, err)
	}
	defer func() {
		if uerr := c.releaseLockAfterFailure(ctx, objectURL, lock.LockHandle); uerr != nil {
			if err == nil {
				err = fmt.Errorf("messages deleted from %s, but %s", name, strandedLockAdvice(objectURL, uerr))
			} else {
				err = fmt.Errorf("%w; %s", err, strandedLockAdvice(objectURL, uerr))
			}
		}
	}()

	transport, err = c.resolveWriteTransport(transport, lock.CorrNr, "DeleteMessages")
	if err != nil {
		return err
	}
	params := url.Values{"lockHandle": {lock.LockHandle}}
	if transport != "" {
		params.Set("corrNr", transport)
	}
	if _, err = c.transport.Request(ctx, objectURL, &RequestOptions{
		Method:      http.MethodPut,
		Query:       params,
		Body:        body,
		ContentType: "application/vnd.sap.adt.mc.messageclass+xml",
		Stateful:    true, // the handles belong to this session
	}); err != nil {
		return fmt.Errorf("deleting messages of %s: %w", name, err)
	}
	return nil
}

// lockForMessage takes one of the two locks a message save needs.
func (c *Client) lockForMessage(ctx context.Context, lockURL string, params url.Values, accept string) (*LockResult, error) {
	params.Set("accessMode", "MODIFY")
	// Counted as under way until the handle is recorded, as in LockObject.
	c.transport.contextInFlight.Add(1)
	defer c.transport.contextInFlight.Add(-1)
	resp, err := c.transport.Request(ctx, lockURL, &RequestOptions{
		Method:   http.MethodPost,
		Query:    params,
		Accept:   accept,
		Stateful: true,
	})
	if err != nil {
		return nil, err
	}
	res, err := parseLockResult(resp.Body)
	if err != nil {
		return nil, err
	}
	if res.LockHandle == "" {
		return nil, fmt.Errorf("SAP answered without a lock handle")
	}
	c.noteLockOpened(res.LockHandle)
	return res, nil
}

// unlockMessages releases every message lock of the session with one
// UNLOCK_ALL, whose body lists the numbers.
func (c *Client) unlockMessages(ctx context.Context, objectURL string, locked []messageWrite) error {
	if len(locked) == 0 {
		return nil
	}
	ctx, cancel := failureCleanupContext(ctx)
	defer cancel()
	numbers := make([]string, len(locked))
	for i, m := range locked {
		numbers[i] = m.Number
	}
	if _, err := c.transport.Request(ctx, objectURL+"/messages/"+numbers[len(numbers)-1], &RequestOptions{
		Method:      http.MethodPost,
		Query:       url.Values{"_action": {"UNLOCK_ALL"}},
		Body:        []byte("[" + strings.Join(numbers, ", ") + "]"),
		ContentType: "text/plain",
		Stateful:    true,
	}); err != nil {
		return err
	}
	for _, m := range locked {
		c.noteLockClosed(m.LockHandle)
	}
	return nil
}
