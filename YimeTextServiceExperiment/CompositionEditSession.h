#pragma once

#include <msctf.h>

#include "BrokerClient.h"

namespace yime::experiment {

HRESULT ValidateCompositionRangeResult(HRESULT result, ITfRange* range) noexcept;

// The caller already owns a write cookie (for example OnCompositionTerminated).
// Only the unconfirmed composition range is cleared; no selection or other text.
HRESULT ClearCompositionText(TfEditCookie cookie, ITfComposition* composition) noexcept;

using BrokerEditCompletionHandler = void (*)(void* context, ITfContext* editContext,
                                              const BrokerUpdate& update,
                                              HRESULT result) noexcept;
using CompositionCancellationCompletionHandler = void (*)(void* context,
    ITfComposition* expectedComposition, HRESULT result) noexcept;

// Optional trusted adapter gate evaluated inside DoEditSession before any write.
// The queued edit AddRefs this object. If it owns completionContext and the
// composition/plannedTermination slots, those remain alive through completion.
// Null preserves the existing product path; this is not a client-facing API.
struct IBrokerEditExecutionGuard : IUnknown {
    virtual HRESULT ValidateExecution(ITfContext* context) noexcept = 0;
};

// Owned by the service (kept alive by the composition sink). Each new
// broker operation and focus loss revoke all older queued callbacks.
struct PhysicalEditResult {
    bool attempted=false;
    bool superseded=false;
    bool consume(HRESULT result) const noexcept { return attempted || SUCCEEDED(result); }
};

HRESULT ApplyBrokerUpdateToContext(ITfContext* context, TfClientId clientId,
                                   ITfCompositionSink* sink, ITfComposition** composition,
                                   bool* plannedTermination, const BrokerUpdate& update,
                                   RECT* compositionRect = nullptr,
                                   bool* compositionRectValid = nullptr,
                                   bool asynchronous = false,
                                   BrokerEditCompletionHandler completionHandler = nullptr,
                                   void* completionContext = nullptr,
                                   IBrokerEditExecutionGuard* executionGuard = nullptr,
                                   uint64_t* epoch = nullptr,
                                   PhysicalEditResult* physical = nullptr) noexcept;

HRESULT CancelCompositionInContext(ITfContext* context, TfClientId clientId,
                                    ITfCompositionSink* sink, ITfComposition** composition,
                                    bool* plannedTermination,
                                    CompositionCancellationCompletionHandler completionHandler,
                                    void* completionContext) noexcept;

}  // namespace yime::experiment
