package embedded

// APC application ZADT_VSP: the WebSocket endpoint /sap/bc/apc/sap/zadt_vsp
// that vsp talks to, handled by ZCL_VSP_APC_HANDLER (a stateful WebSocket,
// CL_APC_WSP_EXT_STATEFUL_BASE, no subprotocol). vsp install creates and
// activates it; it used to be a manual step in transaction SAPC.
//
// This is the definition as ADT edits it (source/main of the SAPC object).
// SAP fills in the administrative fields (created/changed by, on, at).

// APCApplicationName is the APC application of the WebSocket handler.
const APCApplicationName = "ZADT_VSP"

// APCApplicationDescription is its short text.
const APCApplicationDescription = "VSP WebSocket Handler"

// APCApplicationPath is the ICF path SAP serves it under.
const APCApplicationPath = "/sap/bc/apc/sap/zadt_vsp"

// APCApplicationDefinition: path, handler class, stateful.
const APCApplicationDefinition = `<?xml version="1.0" encoding="utf-8"?>` +
	`<asx:abap xmlns:asx="http://www.sap.com/uc_object_type_group/sapc/abapxml"><CONTENT><APC_COMPLETE>` +
	`<HEADER><APPLICATION_ID>ZADT_VSP</APPLICATION_ID><VERSION>A</VERSION>` +
	`<PATH>/sap/bc/apc/sap/zadt_vsp</PATH><CLASS_NAME>ZCL_VSP_APC_HANDLER</CLASS_NAME>` +
	`<VSI_PROFILE_SEND/><VSI_PROFILE_RECEIVE/><PROTOCOL_TYPE_ID/><APPLICATION_VERSION>1</APPLICATION_VERSION>` +
	`<STATEFUL>X</STATEFUL><TCP_FRAMING/><CONNECTION_TYPE/><ABAP_LANGUAGE_VERSION/></HEADER>` +
	`<TEXT><APPLICATION_ID>ZADT_VSP</APPLICATION_ID><VERSION>A</VERSION><LANG>E</LANG>` +
	`<DESCRIPTION>VSP WebSocket Handler</DESCRIPTION></TEXT>` +
	`</APC_COMPLETE><SUPERCLASS/></CONTENT></asx:abap>`
