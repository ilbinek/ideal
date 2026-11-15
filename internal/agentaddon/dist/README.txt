The server add-on's extension library is put here before Ideal is built:

    dist/linux/ideal_agent_x64.so
    dist/windows/ideal_agent_x64.dll

Build it with `task agent:ext`, or by hand:

    go build -buildmode=c-shared -o internal/agentaddon/dist/linux/ideal_agent_x64.so ./agent/ext

The library files are not kept in git. A build of Ideal made without them
works, but has no add-on to give to the servers it runs.
