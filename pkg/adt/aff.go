package adt

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// affCollections are the object types whose source ADT serves in the ABAP file
// format (github.com/SAP/abap-file-formats), with the collection below
// /sap/bc/adt that holds them. Most are JSON, some are DDL text. Which of them
// a system has depends on its release.
var affCollections = map[string]string{
	"AIFD": "aif/aifdtyp",
	"AIFF": "aif/fixvalue",
	"AIFI": "aif/aifityp",
	"AIFN": "aif/aifntyp",
	"AIFP": "aif/check",
	"AIFR": "aif/aifrtyp",
	"AOBJ": "archivingobjects/objects",
	"APIC": "wbobj/apictyp",
	"APLO": "applicationlog/objects",
	"APOB": "applicationobjects/objects",
	"BGQC": "bgqc/bgprocessingcontexts",
	"CDBO": "databrowser/objects",
	"CFDF": "customfields/objects",
	"CHDO": "changedocuments/objects",
	"COTA": "conn/commtargets",
	"CSNM": "csn/csnm",
	"DCAT": "datacategories/objects",
	"DESD": "ddic/desd",
	"DMON": "abapdaemons/applications",
	"DOBJ": "destructionobjects/objects",
	"DRTY": "ddic/drty/sources",
	"DSFD": "ddic/dsfd/sources",
	"DSFI": "ddic/dsfi",
	"DTSC": "ddic/dtsc/sources",
	"EEEC": "businessservices/eeecevc",
	"EVTB": "businessservices/evtbevb",
	"EVTO": "businessservices/evtoevo",
	"GSMP": "metricproviders",
	"ILMB": "ilmobjects/objects",
	"INTM": "islm/intelligentmodel",
	"INTS": "islm/intelligentscenario",
	"NONT": "businessobjects/nontnot",
	"NROB": "numberranges/objects",
	"NTTA": "notebasic/assignments",
	"NTTY": "notebasic/notetypes",
	"RONT": "businessobjects/rontrot",
	"RVBC": "analytics/reviewbooklets",
	"SAIA": "ideactions/objects",
	"SAJC": "applicationjob/catalogs",
	"SAJT": "applicationjob/templates",
	"SCP1": "bct/scp1bcs",
	"SFPF": "formobjects/sfpf5f",
	"SIAD": "aps/cloud/iam/siad",
	"SITO": "sit/sitotyp",
	"SMBC": "bct/smbctyp",
	"SMTG": "emailtemplates/templates",
	"SPRV": "businessservices/servprovs",
	"SUCO": "aps/iam/suco",
	"SUSI": "aps/iam/susi",
	"SWCR": "swc/relations",
	"UIAD": "fiori/uiad",
	"UIPG": "fiori/uipgtyp",
	"UIST": "fiori/uisttop",
}

// IsAFFType reports whether GetAFFSource reads the object type.
func IsAFFType(objectType string) bool {
	return affCollections[objectType] != ""
}

// GetAFFSource reads the source of an object ADT keeps in the ABAP file
// format, e.g. a number range object (NROB), as SAP sends it.
func (c *Client) GetAFFSource(ctx context.Context, objectType, name string) (string, error) {
	collection := affCollections[objectType]
	if collection == "" {
		return "", fmt.Errorf("unsupported object type: %s", objectType)
	}
	if err := c.checkSafety(OpRead, "GetAFFSource"); err != nil {
		return "", err
	}
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/"+collection+"/"+url.PathEscape(strings.ToLower(name))+"/source/main", &RequestOptions{
		Method: http.MethodGet,
		Accept: "application/json, */*",
	})
	if IsNotFoundError(err) {
		return "", fmt.Errorf("%s %s does not exist, or this release does not have the type in ADT: %w", objectType, name, err)
	}
	if err != nil {
		return "", fmt.Errorf("reading %s %s: %w", objectType, name, err)
	}
	return string(resp.Body), nil
}
