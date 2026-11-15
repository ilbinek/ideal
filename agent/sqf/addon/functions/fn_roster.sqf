/*
 * ideal_agent_fnc_roster
 *
 * Sends the full list of connected users, as getUserInfo describes them: for
 * each one the Steam id, the name, the owner id, whether it is a headless
 * client, and the admin state (0 none, 1 voted in, 2 logged in).
 *
 * The list goes out in parts of 20, numbered as one generation, the last part
 * marked: a full server's list is too long for one call into the extension.
 */

private _rows = _this apply { [_x select 2, _x select 4, _x select 1, _x select 7, _x select 8] };

ideal_agent_rosterGen = ideal_agent_rosterGen + 1;

private _total = count _rows;
if (_total == 0) exitWith {
    ["players", [ideal_agent_rosterGen, true, []]] call ideal_agent_fnc_send;
};

private _from = 0;
while { _from < _total } do {
    private _part = _rows select [_from, 20];
    _from = _from + 20;
    ["players", [ideal_agent_rosterGen, _from >= _total, _part]] call ideal_agent_fnc_send;
};
