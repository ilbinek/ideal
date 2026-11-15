/*
 * ideal_agent_fnc_send
 *
 * Reports something to Ideal: a kind and an array of plain values (numbers,
 * strings, booleans, arrays of those). The extension only queues it, so this
 * returns at once whether Ideal is listening or not.
 *
 * A report that could not be passed on is logged the first time and never
 * stops the mission.
 */

params ["_kind", "_data"];

private _answer = "ideal_agent" callExtension ["up", [_kind, _data]];

if ((_answer select 1) != 0 || { (_answer select 2) != 0 }) then {
    if (isNil "ideal_agent_complained") then {
        ideal_agent_complained = true;
        diag_log text format [
            "[IDEAL] The agent could not pass on a '%1' report: %2 (code %3, error %4). Further failures are not logged.",
            _kind, _answer select 0, _answer select 1, _answer select 2
        ];
    };
};
