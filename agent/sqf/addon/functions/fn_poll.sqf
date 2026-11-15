/*
 * ideal_agent_fnc_poll
 *
 * Fetches what Ideal has asked for. The extension hands a command over as the
 * text of an array, [id, name, [arguments]], in parts if it is long: the first
 * character of each answer says whether more follows ("1") or this was the
 * last part ("0"). The text is read with parseSimpleArray, which only reads
 * data and never runs code.
 *
 * At most a few commands per tick, so that nothing Ideal sends can stall a frame.
 */

for "_n" from 1 to 8 do {
    private _out = "ideal_agent" callExtension "poll";
    if (_out isEqualTo "") exitWith {};

    ideal_agent_partial = ideal_agent_partial + (_out select [1]);

    if ((_out select [0, 1]) isEqualTo "0") then {
        private _command = parseSimpleArray ideal_agent_partial;
        ideal_agent_partial = "";
        if (count _command == 3) then {
            _command call ideal_agent_fnc_handle;
        };
    };
};
