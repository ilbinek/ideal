/*
 * ideal_agent_fnc_handle
 *
 * Carries out one command from Ideal and reports how it went:
 * ["result", [id, succeeded, value or reason]].
 *
 * Commands:
 *   ping                          proves that a round trip works
 *   resync                        Ideal has (re)connected and knows nothing: send the
 *                                 mission and the full list of who is connected now,
 *                                 not at the next half minute
 *   say [text]                    shows a line in the chat of everyone in the mission
 *   servercmd [password, command] runs a server command such as #kick or #lock, with
 *                                 the serverCommandPassword of the server's config
 *   sqf [code]                    runs code a full admin typed into Ideal's console and
 *                                 answers [text of the result, was it cut, was there none]
 *
 * After #shutdown the process ends, and the answer may never leave. Ideal
 * knows that and watches the process instead.
 */

params ["_id", "_name", "_args"];

private _result = switch (_name) do {
    case "ping": { [true, diag_tickTime] };
    case "resync": {
        ["mission", [missionName, worldName]] call ideal_agent_fnc_send;
        ((allUsers apply { getUserInfo _x }) select { count _x > 8 }) call ideal_agent_fnc_roster;
        [true, ""]
    };
    case "say": {
        _args params [["_text", "", [""]]];
        // -2: every client, not the server itself. What the server sends is
        // not subject to a mission's CfgRemoteExec restrictions.
        _text remoteExec ["systemChat", -2];
        [true, ""]
    };
    case "servercmd": {
        _args params [["_password", "", [""]], ["_command", "", [""]]];
        if (_password serverCommand _command) then { [true, ""] } else { [false, "refused"] };
    };
    case "sqf": {
        // The code is called from here and so has this function's variables
        // in reach. What is needed after it is kept under a name nobody
        // writes by accident, and put back.
        private _ideal_agent_keep = [_id, _args param [0, "", [""]]];
        private _ideal_agent_value = [] call compile (_ideal_agent_keep select 1);
        _id = _ideal_agent_keep select 0;
        private _nothing = isNil "_ideal_agent_value";
        private _text = if (_nothing) then { "" } else { str _ideal_agent_value };
        // One call into the extension carries the answer.
        private _cut = count _text > 8000;
        if (_cut) then { _text = _text select [0, 8000]; };
        [true, [_text, _cut, _nothing]]
    };
    default { [false, format ["This version of the add-on does not know the command '%1'.", _name]] };
};

["result", [_id, _result select 0, _result select 1]] call ideal_agent_fnc_send;
