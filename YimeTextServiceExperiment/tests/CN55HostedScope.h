#pragma once
#include <windows.h>
#include <string>
namespace cn55vm {
inline bool hasEnv(const wchar_t* key, const wchar_t* expected) {
    wchar_t buffer[128]{};
    DWORD length = GetEnvironmentVariableW(key, buffer, 128);
    return length && length < 128 && std::wstring(buffer, length) == expected;
}
inline bool hosted() {
    return hasEnv(L"GITHUB_ACTIONS", L"true") && hasEnv(L"RUNNER_ENVIRONMENT", L"github-hosted") &&
           hasEnv(L"GITHUB_REPOSITORY", L"tsaanghwang/Yime") &&
           hasEnv(L"GITHUB_REF", L"refs/heads/validation/cn55-registration-20261214");
}
}
