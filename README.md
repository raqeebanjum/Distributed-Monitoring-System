# Distributed Monitoring System

A self-hosted, distributed uptime monitor written in Go. A central server stores
the checks you want to watch, small agents run those checks from different
machines and networks, and the server combines their results into an up/down
state.

Work in progress: the server API, the SQLite store and the agent are in place.
Setup and usage instructions will be added before the v0.1.0 release.
