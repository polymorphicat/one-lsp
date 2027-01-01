# Slow queries and remaining reference differences

The [main latency report](README.md) gives the pooled P95 and P99. The tables
here identify specific calls to investigate. Each row shows the **median of
three requests at the same position** in milliseconds. There was a fresh
process for each 100-position trial. An identifier such as A13 means
zero-based query 13 of [sample A](../../accuracy/plans/ts.json). The B cases
come from [sample B](../../accuracy/second/ts.json). Links open the pinned
VS Code source at the relevant line. All these queries start at a use.

The final column counts reference starts returned only by the TypeScript
server after separating the planned declaration. A zero in this column is
compatible with a slow lookup. All 200 definitions matched their targets.

## Twelve slowest reference queries on the local build

| Case | Name | Caller | 0.28.0 | Local | Native | Other differences |
| --- | --- | --- | ---: | ---: | ---: | ---: |
| B22 | `add` | [treeView.ts L668](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/browser/parts/views/treeView.ts#L668) | 8,215.0 | 6,798.6 | 2,218.4 | 0 |
| B63 | `get` | [extensionsActions.test.ts L1291](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/contrib/extensions/test/electron-sandbox/extensionsActions.test.ts#L1291) | 8,889.6 | 6,653.2 | 1,535.8 | 0 |
| A91 | `dispose` | [editorGroupModel.test.ts L1790](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/test/browser/parts/editor/editorGroupModel.test.ts#L1790) | 7,195.2 | 6,619.9 | 11,099.9 | 279 |
| B87 | `get` | [diffEditorWidget.ts L463](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/editor/browser/widget/diffEditor/diffEditorWidget.ts#L463) | 8,830.4 | 6,605.0 | 1,885.1 | 10 |
| B0 | `localize` | [keybindingLabels.ts L84](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/common/keybindingLabels.ts#L84) | 4,145.9 | 6,312.6 | 4,305.9 | 1 |
| B23 | `get` | [webviewCommands.ts L129](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/contrib/webviewPanel/browser/webviewCommands.ts#L129) | 10,576.7 | 6,308.9 | 2,041.2 | 7 |
| B89 | `dispose` | [notebook.contribution.ts L577](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/contrib/notebook/browser/notebook.contribution.ts#L577) | 7,259.9 | 6,293.1 | 1,269.3 | 240 |
| B16 | `toString` | [abstractCodeEditorService.ts L238](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/editor/browser/services/abstractCodeEditorService.ts#L238) | 6,069.3 | 5,899.8 | 2,711.9 | 289 |
| A2 | `add` | [explorerDecorationsProvider.ts L57](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/contrib/files/browser/views/explorerDecorationsProvider.ts#L57) | 20,397.1 | 5,805.8 | 3,347.6 | 0 |
| A80 | `get` | [testResult.ts L610](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/contrib/testing/common/testResult.ts#L610) | 7,788.7 | 5,765.0 | 2,641.7 | 10 |
| B69 | `dispose` | [chatEditingSession.ts L417](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/contrib/chat/browser/chatEditing/chatEditingSession.ts#L417) | 7,713.7 | 5,763.9 | 10,886.2 | 270 |
| A69 | `dispose` | [editorGutter.ts L57](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/contrib/mergeEditor/browser/view/editorGutter.ts#L57) | 6,045.5 | 5,696.0 | 12,793.6 | 273 |

## Twelve slowest definition queries on the local build

| Case | Name | Caller | 0.28.0 | Local | Native | Other differences |
| --- | --- | --- | ---: | ---: | ---: | ---: |
| A0 | `toString` | [testService.test.ts L86](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/contrib/testing/test/common/testService.test.ts#L86) | 289.8 | 684.4 | 30.0 | 0 |
| B2 | `deregisterLogger` | [extHostLoggerService.ts L30](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/api/node/extHostLoggerService.ts#L30) | 280.3 | 416.6 | 48.6 | 0 |
| B1 | `indexAt` | [rangeMap.test.ts L280](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/test/browser/ui/list/rangeMap.test.ts#L280) | 132.0 | 328.8 | 14.6 | 0 |
| B59 | `dispose` | [findModel.test.ts L2051](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/editor/contrib/find/test/browser/findModel.test.ts#L2051) | 245.9 | 324.9 | 34.2 | 0 |
| A47 | `getSessions` | [editSessionsStorageService.ts L369](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/contrib/editSessions/browser/editSessionsStorageService.ts#L369) | 163.4 | 312.5 | 338.0 | 0 |
| A91 | `dispose` | [editorGroupModel.test.ts L1790](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/test/browser/parts/editor/editorGroupModel.test.ts#L1790) | 174.0 | 294.0 | 35.0 | 279 |
| B95 | `fromStrict` | [extHostQuickOpen.ts L599](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/api/common/extHostQuickOpen.ts#L599) | 211.3 | 288.0 | 102.8 | 0 |
| B90 | `pushElement` | [notebookMulticursor.ts L403](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/contrib/notebook/browser/contrib/multicursor/notebookMulticursor.ts#L403) | 354.1 | 282.7 | 123.9 | 0 |
| A16 | `getSourceActions` | [notebookEditorWidgetContextKeys.ts L185](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/contrib/notebook/browser/viewParts/notebookEditorWidgetContextKeys.ts#L185) | 297.6 | 278.2 | 7.4 | 0 |
| B86 | `add` | [searchResult.ts L205](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/contrib/search/browser/searchTreeModel/searchResult.ts#L205) | 174.1 | 265.9 | 40.1 | 0 |
| B44 | `resolve` | [storedFileWorkingCopyManager.test.ts L381](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/services/workingCopy/test/browser/storedFileWorkingCopyManager.test.ts#L381) | 176.3 | 263.6 | 76.2 | 0 |
| B58 | `isDirty` | [textFileEditorModelManager.test.ts L283](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/services/textfile/test/browser/textFileEditorModelManager.test.ts#L283) | 200.9 | 259.7 | 42.2 | 32 |

## Reference differences beyond the planned declaration

Over the 200 positions, all local reference starts appeared in the native
reply. The native server returned 2,332 additional starts, counting the
same physical location separately for different queries. Of these, 191
were the planned declarations. The other 2,141 were spread across 50
queries. The remaining 150 queries were identical or differed only by the
planned declaration. Both servers received `includeDeclaration: false`.

The extra positions concentrate on `dispose` (1,632) and
`toString` (298). This comparison identifies disagreements with
one native server version. It cannot determine the correct set of related
implementations for a given receiver.

The local and native replies were independently stable across all three
trials, so each query appears once below. Local and native counts use unique
repository-relative paths and UTF-16 starts. The planned column records
whether the control alone returned the selected declaration. The [complete
delta list](checks/reference-deltas.json.gz) includes all differences, even
those that consist solely of a declaration. The [main report](README.md#location-checks)
retains all of them in the recall calculation.

| Case | Name | Declaration | Local | Native | Planned | Other |
| --- | --- | --- | ---: | ---: | ---: | ---: |
| A98 | `dispose` | [findController.ts L165](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/editor/contrib/find/browser/findController.ts#L165) | 4290 | 4582 | 1 | 291 |
| B16 | `toString` | [uri.ts L382](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/common/uri.ts#L382) | 2322 | 2612 | 1 | 289 |
| A91 | `dispose` | [instantiationServiceMock.ts L133](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/platform/instantiation/test/common/instantiationServiceMock.ts#L133) | 4276 | 4556 | 1 | 279 |
| B85 | `dispose` | [lifecycle.ts L379](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/common/lifecycle.ts#L379) | 4266 | 4546 | 1 | 279 |
| A69 | `dispose` | [lifecycle.ts L484](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/common/lifecycle.ts#L484) | 4272 | 4546 | 1 | 273 |
| B69 | `dispose` | [lifecycle.ts L484](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/common/lifecycle.ts#L484) | 4275 | 4546 | 1 | 270 |
| B89 | `dispose` | [lifecycle.ts L278](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/common/lifecycle.ts#L278) | 4305 | 4546 | 1 | 240 |
| B58 | `isDirty` | [textfiles.ts L532](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/services/textfile/common/textfiles.ts#L532) | 182 | 215 | 1 | 32 |
| B20 | `getStartPosition` | [range.ts L300](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/editor/common/core/range.ts#L300) | 197 | 212 | 1 | 14 |
| A41 | `getModel` | [editorBrowser.ts L1208](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/editor/browser/editorBrowser.ts#L1208) | 890 | 902 | 1 | 11 |
| A80 | `get` | [base.ts L28](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/common/observableInternal/base.ts#L28) | 616 | 627 | 1 | 10 |
| B87 | `get` | [base.ts L28](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/common/observableInternal/base.ts#L28) | 616 | 627 | 1 | 10 |
| A42 | `getValue` | [textModel.ts L759](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/editor/common/model/textModel.ts#L759) | 495 | 505 | 1 | 9 |
| B75 | `toString` | [buffer.ts L114](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/common/buffer.ts#L114) | 366 | 376 | 1 | 9 |
| A35 | `openEditor` | [editorService.ts L521](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/services/editor/browser/editorService.ts#L521) | 375 | 384 | 1 | 8 |
| B9 | `openEditor` | [editorService.ts L521](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/services/editor/browser/editorService.ts#L521) | 375 | 384 | 1 | 8 |
| A13 | `read` | [base.ts L58](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/common/observableInternal/base.ts#L58) | 867 | 875 | 1 | 7 |
| A87 | `get` | [instantiation.ts L33](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/platform/instantiation/common/instantiation.ts#L33) | 2777 | 2785 | 1 | 7 |
| B23 | `get` | [instantiation.ts L33](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/platform/instantiation/common/instantiation.ts#L33) | 2777 | 2785 | 1 | 7 |
| A28 | `clear` | [lifecycle.ts L399](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/common/lifecycle.ts#L399) | 542 | 549 | 1 | 6 |
| B92 | `read` | [base.ts L58](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/common/observableInternal/base.ts#L58) | 868 | 875 | 1 | 6 |
| A32 | `stub` | [instantiationServiceMock.ts L46](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/platform/instantiation/test/common/instantiationServiceMock.ts#L46) | 1116 | 1122 | 1 | 5 |
| A40 | `createInstance` | [instantiationService.ts L117](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/platform/instantiation/common/instantiationService.ts#L117) | 2802 | 2808 | 1 | 5 |
| B29 | `createInstance` | [instantiationService.ts L117](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/platform/instantiation/common/instantiationService.ts#L117) | 2802 | 2808 | 1 | 5 |
| B60 | `getWordUntilPosition` | [model.ts L1003](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/editor/common/model.ts#L1003) | 13 | 19 | 1 | 5 |
| B82 | `stub` | [instantiationServiceMock.ts L43](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/platform/instantiation/test/common/instantiationServiceMock.ts#L43) | 1116 | 1122 | 1 | 5 |
| A4 | `createInstance` | [instantiation.ts L55](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/platform/instantiation/common/instantiation.ts#L55) | 2803 | 2808 | 1 | 4 |
| A9 | `revive` | [uri.ts L400](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/common/uri.ts#L400) | 547 | 552 | 1 | 4 |
| A29 | `set` | [testRPCProtocol.ts L115](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/api/test/common/testRPCProtocol.ts#L115) | 143 | 148 | 1 | 4 |
| A67 | `set` | [contextkey.ts L2019](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/platform/contextkey/common/contextkey.ts#L2019) | 1057 | 1062 | 1 | 4 |
| B30 | `set` | [contextkey.ts L2019](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/platform/contextkey/common/contextkey.ts#L2019) | 1057 | 1062 | 1 | 4 |
| B51 | `createInstance` | [instantiation.ts L55](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/platform/instantiation/common/instantiation.ts#L55) | 2803 | 2808 | 1 | 4 |
| B88 | `resolve` | [textFileEditorModel.ts L282](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/services/textfile/common/textFileEditorModel.ts#L282) | 143 | 148 | 1 | 4 |
| B56 | `stubPromise` | [instantiationServiceMock.ts L75](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/platform/instantiation/test/common/instantiationServiceMock.ts#L75) | 213 | 217 | 1 | 3 |
| A10 | `affectsConfiguration` | [configuration.ts L70](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/platform/configuration/common/configuration.ts#L70) | 631 | 634 | 1 | 2 |
| A18 | `autorun` | [autorun.ts L15](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/common/observableInternal/autorun.ts#L15) | 215 | 218 | 1 | 2 |
| B5 | `pick` | [quickInput.ts L869](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/platform/quickinput/common/quickInput.ts#L869) | 103 | 106 | 1 | 2 |
| B96 | `setPosition` | [editorCommon.ts L321](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/editor/common/editorCommon.ts#L321) | 136 | 139 | 1 | 2 |
| A7 | `getTitle` | [editorInput.ts L164](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/workbench/common/editor/editorInput.ts#L164) | 32 | 34 | 1 | 1 |
| A14 | `localize` | [nls.ts L76](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/nls.ts#L76) | 12729 | 12730 | 0 | 1 |
| A33 | `TfIdfCalculator` | [tfIdf.ts L52](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/common/tfIdf.ts#L52) | 21 | 23 | 1 | 1 |
| A64 | `localize2` | [nls.ts L132](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/nls.ts#L132) | 1651 | 1652 | 0 | 1 |
| A71 | `observableValue` | [base.ts L391](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/common/observableInternal/base.ts#L391) | 213 | 214 | 0 | 1 |
| A73 | `localize` | [nls.ts L62](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/nls.ts#L62) | 12729 | 12730 | 0 | 1 |
| A81 | `timeout` | [async.ts L514](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/common/async.ts#L514) | 559 | 560 | 0 | 1 |
| A89 | `lineAt` | [vscode.d.ts L163](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vscode-dts/vscode.d.ts#L163) | 13 | 15 | 1 | 1 |
| B0 | `localize` | [nls.ts L62](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/nls.ts#L62) | 12729 | 12730 | 0 | 1 |
| B10 | `localize` | [nls.ts L76](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/nls.ts#L76) | 12729 | 12730 | 0 | 1 |
| B25 | `clear` | [lifecycle.ts L534](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/common/lifecycle.ts#L534) | 180 | 182 | 1 | 1 |
| B26 | `h` | [dom.ts L2259](https://github.com/microsoft/vscode/blob/f1a4fb101478ce6ec82fe9627c43efbf9e98c813/src/vs/base/browser/dom.ts#L2259) | 228 | 229 | 0 | 1 |
