@testable import CallosumDesktopUI
import Testing

@Test(arguments: [
    (".M", "Modified"), ("M.", "Modified"), ("A.", "Added"), ("AM", "Added"),
    (".D", "Deleted"), ("MD", "Deleted"), ("R.", "Renamed"), ("??", "Untracked"),
    ("UU", "Conflicted"), ("AA", "Conflicted"), ("DD", "Conflicted"), ("AU", "Conflicted"),
])
func reviewStatusNamesGitCodes(code: String, title: String) {
    #expect(ReviewStatus(porcelain: code).title == title)
}

@Test func anUnrecognizedReviewStatusStaysVisible() {
    #expect(ReviewStatus(porcelain: "X.").letter == "X.")
}
