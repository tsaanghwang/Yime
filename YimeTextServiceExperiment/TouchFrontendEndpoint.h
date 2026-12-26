#pragma once
#include <msctf.h>
#include <memory>

// Owned and polled exclusively on the activated TIP thread. No COM object is
// used by an IPC worker, and no incoming window message carries a command.
class TouchFrontendEndpoint final {
public:
    TouchFrontendEndpoint(ITfThreadMgr* manager, TfClientId client,
        REFCLSID clsid, REFGUID profile, bool keyFocused);
    ~TouchFrontendEndpoint();
    void Invalidate() noexcept;
    void RetireDocument(ITfDocumentMgr* document,ITfContext* context) noexcept;
    void SetKeyFocus(bool focused) noexcept;
    void SetThreadFocus(bool focused) noexcept;
    // Called while the host thread takes a key. True means this is one of our
    // own registered edit keys and it must not reach the application.
    bool OnHostKey(ITfContext* receiver, WPARAM key, bool down) noexcept;
    // The same observation from the key trace, which cannot stop a key.
    void TraceHostKey(WPARAM key, bool down) noexcept;
#ifdef YIME_TOUCH_FRONTEND_MEMORY_TEST
public: // The memory-only test translation unit exercises the real dispatcher.
#else
private:
#endif
    struct Impl;
    std::shared_ptr<Impl> impl_;
};
